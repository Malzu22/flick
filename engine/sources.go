package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// source gives random access to a file's bytes, wherever they live.
type source interface {
	io.ReaderAt
}

type sendFile struct {
	item Item
	src  source
}

// ---------- plain files ----------

type pathSource struct{ p string }

func (s pathSource) ReadAt(b []byte, off int64) (int, error) {
	f, err := os.Open(s.p)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.ReadAt(b, off)
}

// ---------- Android content:// documents ----------

type uriSource struct {
	e    *Engine
	uri  string
	name string
	size int64

	mu     sync.Mutex
	staged string
}

func (s *uriSource) ReadAt(b []byte, off int64) (int, error) {
	s.mu.Lock()
	staged := s.staged
	s.mu.Unlock()
	if staged != "" {
		return pathSource{staged}.ReadAt(b, off)
	}
	h := s.e.opt.Hooks
	if h == nil {
		return 0, errors.New("no document access")
	}
	fd := h.OpenFD(s.uri)
	if fd < 0 {
		return 0, fmt.Errorf("can't open %s (permission lost?)", s.name)
	}
	f := os.NewFile(uintptr(fd), s.name)
	n, err := f.ReadAt(b, off)
	f.Close()
	if err != nil && err != io.EOF && isNotSeekable(err) {
		// Some providers (cloud drives) only stream: copy it locally once.
		if serr := s.stage(); serr != nil {
			return 0, serr
		}
		return s.ReadAt(b, off)
	}
	return n, err
}

func isNotSeekable(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "illegal seek") || strings.Contains(m, "espipe") || strings.Contains(m, "seek")
}

func (s *uriSource) stage() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.staged != "" {
		return nil
	}
	fd := s.e.opt.Hooks.OpenFD(s.uri)
	if fd < 0 {
		return fmt.Errorf("can't open %s", s.name)
	}
	in := os.NewFile(uintptr(fd), s.name)
	defer in.Close()
	dir := filepath.Join(s.e.opt.DataDir, "staging")
	_ = os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, randID(8))
	out, err := os.Create(p)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(p)
		return err
	}
	out.Close()
	s.staged = p
	return nil
}

// ---------- files held by the interface (drag and drop) ----------

type blobFile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	Rel   string `json:"rel"`
}

type blobWait struct {
	buf  []byte
	done chan error
}

type blobBridge struct {
	e     *Engine
	mu    sync.Mutex
	files map[string]*blobFile
	waits map[string]*blobWait
}

func newBlobBridge(e *Engine) *blobBridge {
	return &blobBridge{e: e, files: map[string]*blobFile{}, waits: map[string]*blobWait{}}
}

func (b *blobBridge) register(list []blobFile) []SourceRef {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]SourceRef, 0, len(list))
	for i := range list {
		f := list[i]
		if f.ID == "" {
			f.ID = randID(8)
		}
		b.files[f.ID] = &f
		out = append(out, SourceRef{Kind: "blob", Ref: f.ID, Name: f.Name, Size: f.Size, MTime: f.MTime, Rel: f.Rel})
	}
	return out
}

type blobSource struct {
	b  *blobBridge
	id string
}

func (s blobSource) ReadAt(p []byte, off int64) (int, error) {
	s.b.mu.Lock()
	f := s.b.files[s.id]
	s.b.mu.Unlock()
	if f == nil {
		return 0, errors.New("file no longer available — please add it again")
	}
	if off >= f.Size {
		return 0, io.EOF
	}
	want := p
	if off+int64(len(want)) > f.Size {
		want = want[:f.Size-off]
	}
	if n, _ := s.b.e.UIClients(); n == 0 {
		return 0, errors.New("the Flick window was closed — files added by drag and drop need it open")
	}
	req := randID(8)
	w := &blobWait{buf: want, done: make(chan error, 1)}
	s.b.mu.Lock()
	s.b.waits[req] = w
	s.b.mu.Unlock()
	defer func() {
		s.b.mu.Lock()
		delete(s.b.waits, req)
		s.b.mu.Unlock()
	}()
	s.b.e.emit(Event{T: "blobReq", Data: map[string]interface{}{"req": req, "id": s.id, "off": off, "len": len(want)}})
	select {
	case err := <-w.done:
		if err != nil {
			return 0, err
		}
	case <-time.After(60 * time.Second):
		return 0, errors.New("timed out reading a dropped file")
	case <-s.b.e.ctx.Done():
		return 0, context.Canceled
	}
	if len(want) < len(p) {
		return len(want), io.EOF
	}
	return len(want), nil
}

// deliver is called by the interface with the bytes of one request.
func (b *blobBridge) deliver(req string, body io.Reader) error {
	b.mu.Lock()
	w := b.waits[req]
	b.mu.Unlock()
	if w == nil {
		return errors.New("unknown request")
	}
	_, err := io.ReadFull(body, w.buf)
	w.done <- err
	return err
}

// ---------- building a file list ----------

func (e *Engine) expand(refs []SourceRef) ([]sendFile, error) {
	var out []sendFile
	used := map[string]bool{}
	uniq := func(rel string) string {
		rel = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(rel, "\\", "/")), "/")
		if !used[strings.ToLower(rel)] {
			used[strings.ToLower(rel)] = true
			return rel
		}
		dir, base := path.Split(rel)
		ext := path.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		for i := 1; ; i++ {
			c := fmt.Sprintf("%s%s (%d)%s", dir, stem, i, ext)
			if !used[strings.ToLower(c)] {
				used[strings.ToLower(c)] = true
				return c
			}
		}
	}
	// Top-level names must be unique too (two folders both called "Photos").
	topUsed := map[string]string{}
	topFor := func(key, name string) string {
		if t, ok := topUsed[key]; ok {
			return t
		}
		t := name
		for i := 1; ; i++ {
			clash := false
			for _, v := range topUsed {
				if strings.EqualFold(v, t) {
					clash = true
					break
				}
			}
			if !clash {
				break
			}
			ext := path.Ext(name)
			t = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
		}
		topUsed[key] = t
		return t
	}
	add := func(it Item, src source) {
		it.FID = len(out)
		out = append(out, sendFile{item: it, src: src})
	}
	for _, r := range refs {
		switch r.Kind {
		case "path":
			st, err := os.Stat(r.Ref)
			if err != nil {
				return nil, fmt.Errorf("can't read %s: %v", filepath.Base(r.Ref), err)
			}
			if !st.IsDir() {
				name := r.Rel
				if name == "" {
					name = topFor(r.Ref, filepath.Base(r.Ref))
				}
				add(Item{Rel: uniq(name), Size: st.Size(), MTime: st.ModTime().UnixMilli()}, pathSource{r.Ref})
				continue
			}
			root := r.Ref
			top := topFor(root, filepath.Base(filepath.Clean(root)))
			err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil // skip unreadable entries
				}
				rel, _ := filepath.Rel(root, p)
				rel = filepath.ToSlash(rel)
				full := top
				if rel != "." {
					full = top + "/" + rel
				}
				if d.IsDir() {
					ents, _ := os.ReadDir(p)
					if len(ents) == 0 {
						add(Item{Rel: uniq(full), Dir: true}, nil)
					}
					return nil
				}
				if isJunkFile(d.Name()) {
					return nil
				}
				if d.Type()&fs.ModeSymlink != 0 {
					st, err := os.Stat(p)
					if err != nil || st.IsDir() {
						return nil
					}
				} else if !d.Type().IsRegular() {
					return nil
				}
				info, err := os.Stat(p)
				if err != nil {
					return nil
				}
				add(Item{Rel: uniq(full), Size: info.Size(), MTime: info.ModTime().UnixMilli()}, pathSource{p})
				return nil
			})
			if err != nil {
				return nil, err
			}
		case "uri":
			rel := r.Rel
			if rel == "" {
				rel = topFor(r.Ref, cleanComponent(r.Name))
			}
			if r.Dir {
				add(Item{Rel: uniq(rel), Dir: true}, nil)
				continue
			}
			add(Item{Rel: uniq(rel), Size: r.Size, MTime: r.MTime}, &uriSource{e: e, uri: r.Ref, name: r.Name, size: r.Size})
		case "blob":
			e.blobs.mu.Lock()
			f := e.blobs.files[r.Ref]
			e.blobs.mu.Unlock()
			if f == nil {
				return nil, errors.New("a dropped file is no longer available")
			}
			rel := r.Rel
			if rel == "" {
				rel = topFor("blob:"+r.Ref, cleanComponent(f.Name))
			} else {
				segs := strings.SplitN(strings.ReplaceAll(rel, "\\", "/"), "/", 2)
				t := topFor("blobtop:"+segs[0], segs[0])
				if len(segs) == 2 {
					rel = t + "/" + segs[1]
				} else {
					rel = t
				}
			}
			add(Item{Rel: uniq(rel), Size: f.Size, MTime: f.MTime}, blobSource{b: e.blobs, id: r.Ref})
		default:
			return nil, fmt.Errorf("unknown source %q", r.Kind)
		}
	}
	return out, nil
}

// streamOf gives a sequential reader for a source (used by code transfers).
type seekBuffered struct {
	sec *io.SectionReader
	br  *bufio.Reader
}

func newSeekBuffered(src source, size int64) *seekBuffered {
	sec := io.NewSectionReader(src, 0, size)
	return &seekBuffered{sec: sec, br: bufio.NewReaderSize(sec, ChunkSize)}
}

func (s *seekBuffered) Read(p []byte) (int, error) { return s.br.Read(p) }

func (s *seekBuffered) Seek(off int64, whence int) (int64, error) {
	n, err := s.sec.Seek(off, whence)
	s.br.Reset(s.sec)
	return n, err
}
