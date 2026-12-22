package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const partialDirName = ".flick-partial"

type receiver struct {
	e         *Engine
	mu        sync.Mutex
	sessions  map[string]*inSession
	partOwner map[string]string // resume key -> session id
	sessDir   string
	stop      chan struct{}
	acceptMu  sync.Mutex
}

type inSession struct {
	mu       sync.Mutex
	SID      string         `json:"sid"`
	FromFP   string         `json:"fromFp"`
	From     DeviceInfo     `json:"from"`
	Items    []Item         `json:"items"`
	Text     string         `json:"text,omitempty"`
	State    string         `json:"state"`
	Error    string         `json:"error,omitempty"`
	Base     string         `json:"base"`
	Created  time.Time      `json:"created"`
	Keys     map[int]string `json:"keys"`
	Finals   map[int]string `json:"finals"`
	Finished map[int]bool   `json:"finished"`
	TID      string         `json:"tid"`
	XID      string         `json:"xid"`
	Last     time.Time      `json:"last"`

	files   map[int]*inFile
	decided chan struct{}
	tr      *Transfer
	dirty   bool
}

// sessionRecord is the on-disk form of an inSession.
type sessionRecord struct {
	SID      string         `json:"sid"`
	FromFP   string         `json:"fromFp"`
	From     DeviceInfo     `json:"from"`
	Items    []Item         `json:"items"`
	Text     string         `json:"text,omitempty"`
	State    string         `json:"state"`
	Error    string         `json:"error,omitempty"`
	Base     string         `json:"base"`
	Created  time.Time      `json:"created"`
	Keys     map[int]string `json:"keys"`
	Finals   map[int]string `json:"finals"`
	Finished map[int]bool   `json:"finished"`
	TID      string         `json:"tid"`
	XID      string         `json:"xid"`
	Last     time.Time      `json:"last"`
}

type inFile struct {
	mu    sync.Mutex
	item  Item
	key   string
	final string
	part  string
	meta  string
	bits  []byte
	n     int
	have  int
	f     *os.File
	done  bool
	dirty bool
	gone  bool // taken over by another session
}

type partMeta struct {
	Key     string `json:"key"`
	Rel     string `json:"rel"`
	Size    int64  `json:"size"`
	MTime   int64  `json:"mtime"`
	Chunk   int    `json:"chunk"`
	Bits    []byte `json:"bits"`
	FromFP  string `json:"fromFp"`
	SID     string `json:"sid"`
	Updated int64  `json:"updated"`
}

func newReceiver(e *Engine) (*receiver, error) {
	r := &receiver{
		e:         e,
		sessions:  map[string]*inSession{},
		partOwner: map[string]string{},
		sessDir:   filepath.Join(e.opt.DataDir, "sessions"),
		stop:      make(chan struct{}),
	}
	if err := os.MkdirAll(r.sessDir, 0o700); err != nil {
		return nil, err
	}
	r.load()
	go r.flushLoop()
	return r, nil
}

func resumeKey(fromFP string, it Item) string {
	h := sha256.Sum256([]byte(fromFP + "\n" + it.Rel + "\n" + strconv.FormatInt(it.Size, 10) + "\n" + strconv.FormatInt(it.MTime, 10)))
	return hex.EncodeToString(h[:12])
}

func (s *inSession) keySet() string {
	ks := make([]string, 0, len(s.Keys))
	for _, k := range s.Keys {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return strings.Join(ks, ",") + "|" + s.Text
}

// ---------- offers ----------

func validateItems(items []Item) error {
	if len(items) > 500000 {
		return errors.New("too many files")
	}
	seen := map[string]bool{}
	for i, it := range items {
		if it.FID != i {
			return errors.New("bad file ids")
		}
		if it.Size < 0 || (it.Dir && it.Size != 0) {
			return errors.New("bad size")
		}
		segs, err := cleanRel(it.Rel)
		if err != nil {
			return err
		}
		k := strings.ToLower(strings.Join(segs, "/"))
		if seen[k] && !it.Dir {
			return errors.New("duplicate file " + it.Rel)
		}
		seen[k] = true
	}
	return nil
}

func (r *receiver) offer(fp string, req *offerReq) (*offerResp, int) {
	if err := validateItems(req.Items); err != nil {
		return &offerResp{State: "failed", Error: err.Error()}, 400
	}
	if len(req.Items) == 0 && strings.TrimSpace(req.Text) == "" {
		return &offerResp{State: "failed", Error: "nothing to send"}, 400
	}
	if len([]rune(req.Text)) > 100000 {
		return &offerResp{State: "failed", Error: "text too long"}, 400
	}
	s := &inSession{
		SID: randID(8), FromFP: fp, From: req.From, Items: req.Items, Text: req.Text, XID: req.XID,
		State: "pending", Created: time.Now(), Last: time.Now(),
		Keys: map[int]string{}, Finals: map[int]string{}, Finished: map[int]bool{},
		files: map[int]*inFile{}, decided: make(chan struct{}),
	}
	for _, it := range req.Items {
		if !it.Dir {
			s.Keys[it.FID] = resumeKey(fp, it)
		}
	}
	set := s.keySet()
	var match *inSession
	r.mu.Lock()
	for _, old := range r.sessions {
		old.mu.Lock()
		// A retry of the same transfer continues the same session.
		same := old.FromFP == fp && old.XID != "" && old.XID == req.XID && old.keySet() == set &&
			(old.State == "pending" || old.State == "accepted" || old.State == "done")
		old.mu.Unlock()
		if same {
			match = old
			break
		}
	}
	if match == nil {
		r.sessions[s.SID] = s
	}
	r.mu.Unlock()
	if match != nil {
		return r.statusOf(match), 200
	}

	set2 := r.e.cfg.settings()
	s.Base = set2.DownloadDir
	trusted := r.e.isTrusted(idFromFP(fp))
	auto := trusted && set2.AutoAcceptTrusted
	if !auto && len(s.Keys) > 0 && r.allHavePartials(s) {
		auto = true // continuing a transfer the user already accepted
	}
	if auto {
		r.accept(s.SID, false)
		return r.statusOf(s), 200
	}
	// Ask the user.
	var total int64
	files, folders := 0, map[string]bool{}
	var names []string
	for _, it := range s.Items {
		if strings.Contains(it.Rel, "/") {
			folders[firstSeg(it.Rel)] = true
		}
		if it.Dir {
			continue
		}
		files++
		total += it.Size
		if len(names) < 6 {
			names = append(names, it.Rel)
		}
	}
	free, _ := diskFree(nearestDir(s.Base))
	rq := &Request{
		ID: s.SID, PeerID: req.From.ID, PeerName: req.From.Name, PeerPlatform: req.From.Platform,
		Trusted: trusted, Count: files, Folders: len(folders), Total: total, Names: names,
		Text: trimText(s.Text, 2000), Free: free, Created: time.Now().UnixMilli(),
	}
	r.e.mu.Lock()
	r.e.requests[s.SID] = rq
	r.e.mu.Unlock()
	r.e.emit(Event{T: "request", Request: rq})
	if h := r.e.opt.Hooks; h != nil {
		what := fmt.Sprintf("%d file(s), %s", files, humanSize(total))
		if files == 0 {
			what = "a message"
		}
		h.Notify(req.From.Name+" wants to send you "+what, "Open Flick to accept")
	}
	go func(sid string) {
		select {
		case <-s.decided:
		case <-time.After(10 * time.Minute):
			r.decline(sid, "No response")
		case <-r.stop:
		}
	}(s.SID)
	return r.statusOf(s), 200
}

func (r *receiver) allHavePartials(s *inSession) bool {
	pd := filepath.Join(s.Base, partialDirName)
	any := false
	for fid, key := range s.Keys {
		if s.Items[fid].Size == 0 {
			continue
		}
		var m partMeta
		if readJSONFile(filepath.Join(pd, key+".json"), &m) != nil || m.FromFP != s.FromFP {
			return false
		}
		any = true
	}
	return any
}

func (r *receiver) get(sid string) *inSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[sid]
}

func (r *receiver) statusOf(s *inSession) *offerResp {
	s.mu.Lock()
	defer s.mu.Unlock()
	resp := &offerResp{SID: s.SID, State: s.State, Error: s.Error, Chunk: ChunkSize}
	if s.State == "accepted" || s.State == "done" {
		for _, it := range s.Items {
			if it.Dir {
				continue
			}
			f := s.files[it.FID]
			st := fileStatus{FID: it.FID}
			if s.Finished[it.FID] || f == nil {
				st.Done = s.Finished[it.FID] || it.Size == 0
				if !st.Done && f == nil {
					st.Missing = [][2]int{{0, numChunks(it.Size) - 1}}
				}
			} else {
				f.mu.Lock()
				if f.done {
					st.Done = true
				} else {
					var miss []int
					for i := 0; i < f.n; i++ {
						if f.bits[i/8]&(1<<(uint(i)%8)) == 0 {
							miss = append(miss, i)
						}
					}
					st.Missing = toRanges(miss)
				}
				f.mu.Unlock()
			}
			resp.Files = append(resp.Files, st)
		}
	}
	return resp
}

func (r *receiver) status(ctx context.Context, fp, sid string, wait time.Duration) (*offerResp, int) {
	s := r.get(sid)
	if s == nil {
		return &offerResp{SID: sid, State: "unknown", Error: "unknown transfer"}, 404
	}
	if s.FromFP != fp {
		return &offerResp{State: "failed", Error: "not yours"}, 403
	}
	if wait > 0 {
		select {
		case <-s.decided:
		case <-time.After(wait):
		case <-ctx.Done():
		}
	}
	return r.statusOf(s), 200
}

// ---------- decisions ----------

// Accept is called from the interface.
func (r *receiver) accept(sid string, trust bool) error {
	s := r.get(sid)
	if s == nil {
		return errors.New("request expired")
	}
	if trust {
		r.e.SetTrusted(s.From.ID, true)
	}
	r.e.mu.Lock()
	delete(r.e.requests, sid)
	r.e.mu.Unlock()
	r.e.emit(Event{T: "requestGone", ID: sid})

	r.acceptMu.Lock()
	defer r.acceptMu.Unlock()
	s.mu.Lock()
	if s.State != "pending" {
		s.mu.Unlock()
		return nil
	}
	base := r.e.cfg.settings().DownloadDir
	items, keys, fromFP := s.Items, s.Keys, s.FromFP
	s.mu.Unlock()
	r.supersede(s.SID, fromFP, keys)
	prep, err := r.prepare(s.SID, fromFP, base, items, keys)
	s.mu.Lock()
	if s.State != "pending" { // cancelled meanwhile
		s.mu.Unlock()
		return nil
	}
	s.Base = base
	if prep != nil {
		s.Finals, s.Finished, s.files = prep.finals, prep.finished, prep.files
	}
	if err != nil {
		s.State = "failed"
		s.Error = err.Error()
	} else {
		s.State = "accepted"
	}
	tr := r.newTransferLocked(s)
	s.dirty = true
	close(s.decided)
	allDone := s.State == "accepted" && r.allFinishedLocked(s)
	s.mu.Unlock()
	r.e.addTransfer(tr)
	r.save(s)
	if err != nil {
		r.e.update(tr, func(t *Transfer) { t.State = StFailed; t.Error = err.Error() })
		r.e.toast("error", "Couldn't receive from "+s.From.Name+": "+err.Error())
		return err
	}
	if allDone {
		r.complete(s)
	}
	return nil
}

func (r *receiver) decline(sid, reason string) {
	s := r.get(sid)
	r.e.mu.Lock()
	delete(r.e.requests, sid)
	r.e.mu.Unlock()
	r.e.emit(Event{T: "requestGone", ID: sid})
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.State == "pending" {
		s.State = "declined"
		s.Error = reason
		close(s.decided)
	}
	s.mu.Unlock()
	go func() {
		time.Sleep(2 * time.Minute) // let the sender see the answer
		r.mu.Lock()
		delete(r.sessions, sid)
		r.mu.Unlock()
	}()
}

type prepared struct {
	finals   map[int]string
	finished map[int]bool
	files    map[int]*inFile
}

// prepare decides final names, creates folders and attaches partial files.
func (r *receiver) prepare(sid, fromFP, base string, items []Item, keys map[int]string) (*prepared, error) {
	p := &prepared{finals: map[int]string{}, finished: map[int]bool{}, files: map[int]*inFile{}}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return p, fmt.Errorf("can't create the download folder: %v", err)
	}
	pd := filepath.Join(base, partialDirName)
	if err := os.MkdirAll(pd, 0o755); err != nil {
		return p, fmt.Errorf("can't write to the download folder: %v", err)
	}
	hidePath(pd)
	// unique top-level names
	tops := map[string]string{}
	taken := r.reservedFinals()
	for _, it := range items {
		segs, _ := cleanRel(it.Rel)
		top := segs[0]
		if _, ok := tops[top]; ok {
			continue
		}
		tops[top] = filepath.Base(uniquePath(filepath.Join(base, top), func(p string) bool { return taken[p] }))
	}
	var need int64
	for _, it := range items {
		segs, _ := cleanRel(it.Rel)
		segs[0] = tops[segs[0]]
		final := filepath.Join(append([]string{base}, segs...)...)
		p.finals[it.FID] = final
		if it.Dir {
			if err := os.MkdirAll(final, 0o755); err != nil {
				return p, fmt.Errorf("can't create folder %s: %v", it.Rel, err)
			}
			p.finished[it.FID] = true
			continue
		}
		key := keys[it.FID]
		f := &inFile{item: it, key: key, final: final, part: filepath.Join(pd, key+".part"), meta: filepath.Join(pd, key+".json"), n: numChunks(it.Size)}
		f.bits = make([]byte, (f.n+7)/8)
		if it.Size == 0 {
			_ = os.MkdirAll(filepath.Dir(final), 0o755)
			if fh, err := os.Create(final); err == nil {
				fh.Close()
				setMTime(final, it.MTime)
			}
			f.done = true
			p.finished[it.FID] = true
			p.files[it.FID] = f
			continue
		}
		var m partMeta
		if readJSONFile(f.meta, &m) == nil && m.FromFP == fromFP && m.Chunk == ChunkSize && len(m.Bits) == len(f.bits) {
			if st, err := os.Stat(f.part); err == nil && st.Size() == it.Size {
				copy(f.bits, m.Bits)
				for i := 0; i < f.n; i++ {
					if f.bits[i/8]&(1<<(uint(i)%8)) != 0 {
						f.have++
					}
				}
			}
		}
		have := int64(f.have) * ChunkSize
		if have > it.Size {
			have = it.Size
		}
		need += it.Size - have
		r.claim(key, sid)
		p.files[it.FID] = f
	}
	if free, err := diskFree(base); err == nil && free > 0 && need > 0 && free < need+(32<<20) {
		return p, fmt.Errorf("not enough storage space (needs %s, %s free)", humanSize(need), humanSize(free))
	}
	return p, nil
}

func (r *receiver) reservedFinals() map[string]bool {
	out := map[string]bool{}
	r.mu.Lock()
	list := make([]*inSession, 0, len(r.sessions))
	for _, s := range r.sessions {
		list = append(list, s)
	}
	r.mu.Unlock()
	for _, s := range list {
		s.mu.Lock()
		if s.State == "accepted" {
			for _, p := range s.Finals {
				out[p] = true
				// reserve the top-level entry too
				if rel, err := filepath.Rel(s.Base, p); err == nil {
					out[filepath.Join(s.Base, strings.Split(filepath.ToSlash(rel), "/")[0])] = true
				}
			}
		}
		s.mu.Unlock()
	}
	return out
}

// supersede retires older unfinished transfers from the same sender whose
// remaining files are all part of the new one (the sender started over).
func (r *receiver) supersede(sid, fromFP string, keys map[int]string) {
	newKeys := map[string]bool{}
	for _, k := range keys {
		newKeys[k] = true
	}
	r.mu.Lock()
	var olds []*inSession
	for _, o := range r.sessions {
		if o.SID != sid && o.FromFP == fromFP {
			olds = append(olds, o)
		}
	}
	r.mu.Unlock()
	for _, o := range olds {
		o.mu.Lock()
		if o.State != "accepted" {
			o.mu.Unlock()
			continue
		}
		left := 0
		covered := true
		for fid, k := range o.Keys {
			if o.Finished[fid] {
				continue
			}
			left++
			if !newKeys[k] {
				covered = false
			}
		}
		if left == 0 || !covered {
			o.mu.Unlock()
			continue
		}
		o.State = "cancelled"
		o.Error = "Replaced by a newer transfer"
		for _, f := range o.files {
			f.mu.Lock()
			if f.f != nil {
				f.f.Close()
				f.f = nil
			}
			f.gone = true
			f.mu.Unlock()
		}
		tid := o.TID
		o.mu.Unlock()
		os.Remove(filepath.Join(r.sessDir, o.SID+".json"))
		if t := r.e.getTransfer(tid); t != nil {
			r.e.update(t, func(t *Transfer) { t.State = StCancelled; t.Error = "Continued in a newer transfer" })
			r.e.removeTransfer(tid)
		}
	}
}

// claim makes sid the owner of a partial file, detaching it from any older session.
func (r *receiver) claim(key, sid string) {
	r.mu.Lock()
	prev := r.partOwner[key]
	r.partOwner[key] = sid
	old := r.sessions[prev]
	r.mu.Unlock()
	if prev == "" || prev == sid || old == nil {
		return
	}
	old.mu.Lock()
	for _, f := range old.files {
		if f.key == key {
			f.mu.Lock()
			f.gone = true
			if f.f != nil {
				f.f.Close()
				f.f = nil
			}
			f.mu.Unlock()
		}
	}
	old.mu.Unlock()
}

func (r *receiver) newTransferLocked(s *inSession) *Transfer {
	title, files, _ := titleFor(s.Items)
	if len(s.Items) == 0 {
		title = "Message"
	}
	var total, have int64
	tf := make([]TFile, 0, len(s.Items))
	for _, it := range s.Items {
		if it.Dir {
			continue
		}
		total += it.Size
		done := s.Finished[it.FID]
		tf = append(tf, TFile{Name: it.Rel, Size: it.Size, Done: done, Path: s.Finals[it.FID]})
		if f := s.files[it.FID]; f != nil && !done {
			h := int64(f.have) * ChunkSize
			if h > it.Size {
				h = it.Size
			}
			have += h
		} else if done {
			have += it.Size
		}
	}
	tid := s.TID
	if tid == "" {
		tid = "in-" + s.SID
		s.TID = tid
	}
	tr := &Transfer{
		ID: tid, Dir: "in", Kind: "lan", PeerID: s.From.ID, PeerName: s.From.Name, PeerPlatform: s.From.Platform,
		Title: title, Count: files, Total: total, State: StActive, Text: s.Text, Started: time.Now(), Files: tf,
		SavedTo: r.savedTo(s), Resumed: have,
	}
	if len(s.Items) > 0 {
		tr.State = StWaiting
	}
	tr.doneBytes.Store(have)
	tr.lastBytes = have
	tr.ctrl = &inCtrl{r: r, sid: s.SID}
	s.tr = tr
	return tr
}

func (r *receiver) savedTo(s *inSession) string {
	tops := map[string]bool{}
	var one string
	for _, it := range s.Items {
		t := firstSeg(it.Rel)
		tops[t] = true
		if one == "" {
			one = s.Finals[it.FID]
			if rel, err := filepath.Rel(s.Base, one); err == nil {
				one = filepath.Join(s.Base, strings.Split(filepath.ToSlash(rel), "/")[0])
			}
		}
	}
	if len(tops) == 1 && one != "" {
		return one
	}
	return s.Base
}

type inCtrl struct {
	r   *receiver
	sid string
}

func (c *inCtrl) pause()  {}
func (c *inCtrl) resume() {}
func (c *inCtrl) cancel() { c.r.cancel(c.sid, "Cancelled", true) }

func (r *receiver) allFinishedLocked(s *inSession) bool {
	for _, it := range s.Items {
		if !s.Finished[it.FID] {
			return false
		}
	}
	return true
}

// ---------- data ----------

func (r *receiver) chunk(fp, sid string, fid, idx int, crc uint32, length int64, body io.Reader) (int, string) {
	s := r.get(sid)
	if s == nil {
		return 404, "unknown transfer"
	}
	if s.FromFP != fp {
		return 403, "not yours"
	}
	s.mu.Lock()
	state := s.State
	f := s.files[fid]
	s.Last = time.Now()
	tr := s.tr
	s.mu.Unlock()
	switch state {
	case "accepted":
	case "cancelled", "declined":
		return 410, "Cancelled by " + r.e.cfg.settings().Name
	case "done":
		return 200, ""
	default:
		return 409, "not accepted"
	}
	if f == nil || idx < 0 || idx >= f.n {
		return 400, "bad chunk"
	}
	want := chunkLen(f.item.Size, idx)
	if length != int64(want) {
		return 400, "bad length"
	}
	f.mu.Lock()
	if f.gone {
		f.mu.Unlock()
		return 410, "superseded"
	}
	if f.done || f.bits[idx/8]&(1<<(uint(idx)%8)) != 0 {
		f.mu.Unlock()
		_, _ = io.Copy(io.Discard, io.LimitReader(body, int64(want)))
		return 200, ""
	}
	if f.f == nil {
		fh, err := os.OpenFile(f.part, os.O_RDWR|os.O_CREATE, 0o644)
		if err != nil {
			f.mu.Unlock()
			return 500, "can't write file: " + err.Error()
		}
		if st, err := fh.Stat(); err == nil && st.Size() != f.item.Size {
			if err := fh.Truncate(f.item.Size); err != nil {
				fh.Close()
				f.mu.Unlock()
				return diskErr(err)
			}
		}
		f.f = fh
	}
	fh := f.f
	f.mu.Unlock()

	bp := getBuf()
	defer putBuf(bp)
	buf := (*bp)[:want]
	if _, err := io.ReadFull(body, buf); err != nil {
		return 400, "short body"
	}
	if crc32c(buf) != crc {
		return 422, "checksum mismatch"
	}
	if _, err := fh.WriteAt(buf, int64(idx)*ChunkSize); err != nil {
		return diskErr(err)
	}
	f.mu.Lock()
	if f.gone || f.f == nil {
		f.mu.Unlock()
		return 410, "superseded"
	}
	newBit := f.bits[idx/8]&(1<<(uint(idx)%8)) == 0
	finish := false
	if newBit {
		f.bits[idx/8] |= 1 << (uint(idx) % 8)
		f.have++
		f.dirty = true
		if f.have == f.n && !f.done {
			f.done = true
			finish = true
		}
	}
	f.mu.Unlock()
	if newBit && tr != nil {
		tr.doneBytes.Add(int64(want))
		tr.mu.Lock()
		if tr.State == StWaiting {
			tr.State = StActive
			tr.Error = ""
		}
		tr.dirty = true
		tr.mu.Unlock()
	}
	if finish {
		if err := r.finalize(s, f); err != nil {
			return 500, err.Error()
		}
	}
	return 200, ""
}

func diskErr(err error) (int, string) {
	if errors.Is(err, syscall.ENOSPC) || strings.Contains(strings.ToLower(err.Error()), "not enough space") || strings.Contains(err.Error(), "disk full") {
		return 507, "Not enough storage space"
	}
	return 500, "Write failed: " + err.Error()
}

func (r *receiver) finalize(s *inSession, f *inFile) error {
	f.mu.Lock()
	fh := f.f
	f.f = nil
	f.mu.Unlock()
	if fh != nil {
		if f.item.Size >= 8<<20 {
			_ = fh.Sync()
		}
		fh.Close()
	}
	s.mu.Lock()
	final := f.final
	s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(final); err == nil {
		final = uniquePath(final, nil)
	}
	if err := os.Rename(f.part, final); err != nil {
		// cross-device or locked: fall back to copy
		if err2 := copyFile(f.part, final); err2 != nil {
			f.mu.Lock()
			f.done = false
			f.have--
			idx := f.n - 1
			f.bits[idx/8] &^= 1 << (uint(idx) % 8)
			f.mu.Unlock()
			return fmt.Errorf("couldn't save %s: %v", filepath.Base(final), err)
		}
		os.Remove(f.part)
	}
	os.Remove(f.meta)
	setMTime(final, f.item.MTime)
	r.mu.Lock()
	if r.partOwner[f.key] == s.SID {
		delete(r.partOwner, f.key)
	}
	r.mu.Unlock()

	s.mu.Lock()
	s.Finals[f.item.FID] = final
	s.Finished[f.item.FID] = true
	s.dirty = true
	all := r.allFinishedLocked(s)
	tr := s.tr
	s.mu.Unlock()
	if tr != nil {
		tr.mu.Lock()
		for i := range tr.Files {
			if tr.Files[i].Name == f.item.Rel {
				tr.Files[i].Done = true
				tr.Files[i].Path = final
				break
			}
		}
		tr.dirty = true
		tr.mu.Unlock()
	}
	if h := r.e.opt.Hooks; h != nil {
		h.FileReceived(final)
	}
	if all {
		r.complete(s)
	}
	return nil
}

func (r *receiver) complete(s *inSession) {
	s.mu.Lock()
	if s.State == "done" {
		s.mu.Unlock()
		return
	}
	s.State = "done"
	s.dirty = true
	tr := s.tr
	name := s.From.Name
	text := s.Text
	nItems := len(s.Items)
	s.mu.Unlock()
	r.save(s)
	if tr != nil {
		r.e.update(tr, func(t *Transfer) {
			t.State = StDone
			t.Verified = nItems > 0
			t.SavedTo = r.savedTo(s)
		})
		v := tr.view()
		if nItems == 0 {
			r.e.toast("text", name+" sent you a message")
			if h := r.e.opt.Hooks; h != nil {
				h.Notify("Message from "+name, trimText(text, 120))
			}
		} else {
			r.e.toast("ok", "Received "+v.Title+" from "+name)
			if h := r.e.opt.Hooks; h != nil {
				h.Notify("Received from "+name, v.Title)
			}
		}
	}
}

func (r *receiver) finish(fp, sid string) (*offerResp, int) {
	s := r.get(sid)
	if s == nil {
		return &offerResp{SID: sid, State: "unknown"}, 404
	}
	if s.FromFP != fp {
		return &offerResp{State: "failed"}, 403
	}
	return r.statusOf(s), 200
}

func (r *receiver) cancelBySender(fp, sid string) {
	s := r.get(sid)
	if s == nil || s.FromFP != fp {
		return
	}
	s.mu.Lock()
	pending := s.State == "pending"
	s.mu.Unlock()
	if pending {
		r.decline(sid, "Cancelled by sender")
		r.e.toast("info", s.From.Name+" cancelled the transfer")
		return
	}
	r.cancel(sid, "Cancelled by "+s.From.Name, true)
}

// cancel stops an incoming transfer and removes its partial data.
func (r *receiver) cancel(sid, reason string, removeParts bool) {
	s := r.get(sid)
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.State != "accepted" && s.State != "pending" {
		s.mu.Unlock()
		return
	}
	wasPending := s.State == "pending"
	s.State = "cancelled"
	s.Error = reason
	if wasPending {
		close(s.decided)
	}
	files := make([]*inFile, 0, len(s.files))
	for _, f := range s.files {
		files = append(files, f)
	}
	tr := s.tr
	s.mu.Unlock()
	for _, f := range files {
		f.mu.Lock()
		if f.f != nil {
			f.f.Close()
			f.f = nil
		}
		if removeParts && !f.done && !f.gone {
			os.Remove(f.part)
			os.Remove(f.meta)
		}
		f.mu.Unlock()
	}
	os.Remove(filepath.Join(r.sessDir, sid+".json"))
	if tr != nil {
		r.e.update(tr, func(t *Transfer) { t.State = StCancelled; t.Error = reason })
	}
}

// ---------- persistence ----------

func (r *receiver) save(s *inSession) {
	s.mu.Lock()
	if s.State != "accepted" && s.State != "done" {
		s.mu.Unlock()
		return
	}
	b := sessionRecord{SID: s.SID, FromFP: s.FromFP, From: s.From, Items: s.Items, Text: s.Text, State: s.State,
		Error: s.Error, Base: s.Base, Created: s.Created, TID: s.TID, XID: s.XID, Last: s.Last}
	keys := map[int]string{}
	for k, v := range s.Keys {
		keys[k] = v
	}
	finals := map[int]string{}
	for k, v := range s.Finals {
		finals[k] = v
	}
	fin := map[int]bool{}
	for k, v := range s.Finished {
		fin[k] = v
	}
	b.Keys, b.Finals, b.Finished = keys, finals, fin
	s.dirty = false
	s.mu.Unlock()
	_ = writeJSONFile(filepath.Join(r.sessDir, b.SID+".json"), &b)
}

func (r *receiver) flushMetas(s *inSession) {
	s.mu.Lock()
	files := make([]*inFile, 0, len(s.files))
	for _, f := range s.files {
		files = append(files, f)
	}
	dirty := s.dirty
	s.mu.Unlock()
	for _, f := range files {
		f.mu.Lock()
		if !f.dirty || f.done || f.gone {
			f.mu.Unlock()
			continue
		}
		m := partMeta{Key: f.key, Rel: f.item.Rel, Size: f.item.Size, MTime: f.item.MTime, Chunk: ChunkSize,
			Bits: append([]byte(nil), f.bits...), FromFP: s.FromFP, SID: s.SID, Updated: time.Now().UnixMilli()}
		f.dirty = false
		fh := f.f
		f.mu.Unlock()
		if fh != nil {
			_ = fh.Sync() // data first, then the record of it
		}
		_ = writeJSONFile(f.meta, &m)
	}
	if dirty {
		r.save(s)
	}
}

func (r *receiver) flushLoop() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-r.stop:
			return
		case <-t.C:
			n++
			r.mu.Lock()
			list := make([]*inSession, 0, len(r.sessions))
			for _, s := range r.sessions {
				list = append(list, s)
			}
			r.mu.Unlock()
			for _, s := range list {
				r.flushMetas(s)
				s.mu.Lock()
				stale := s.State == "accepted" && time.Since(s.Last) > 24*time.Hour
				sid := s.SID
				s.mu.Unlock()
				if stale {
					r.cancel(sid, "The sender never came back", false)
					continue
				}
				s.mu.Lock()
				idle := s.State == "accepted" && time.Since(s.Last) > 8*time.Second
				tr := s.tr
				s.mu.Unlock()
				if idle && tr != nil {
					tr.mu.Lock()
					if tr.State == StActive {
						tr.State = StWaiting
						tr.Error = "Waiting for " + s.From.Name
						tr.dirty = true
					}
					tr.mu.Unlock()
				}
			}
			if n%900 == 0 { // every 30 min
				r.cleanup()
			}
		}
	}
}

func (r *receiver) shutdown() {
	select {
	case <-r.stop:
		return
	default:
	}
	close(r.stop)
	r.mu.Lock()
	list := make([]*inSession, 0, len(r.sessions))
	for _, s := range r.sessions {
		list = append(list, s)
	}
	r.mu.Unlock()
	unfinished := false
	for _, s := range list {
		r.flushMetas(s)
		s.mu.Lock()
		for _, f := range s.files {
			f.mu.Lock()
			if f.f != nil {
				f.f.Close()
				f.f = nil
			}
			f.mu.Unlock()
		}
		if s.State == "accepted" {
			unfinished = true
		}
		s.mu.Unlock()
	}
	if !unfinished { // leave no empty hidden folder behind
		_ = os.Remove(filepath.Join(r.e.cfg.settings().DownloadDir, partialDirName))
	}
}

// load restores accepted transfers after a restart so senders can resume.
func (r *receiver) load() {
	ents, _ := os.ReadDir(r.sessDir)
	for _, de := range ents {
		if !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		p := filepath.Join(r.sessDir, de.Name())
		var s inSession
		if readJSONFile(p, &s) != nil || s.SID == "" {
			os.Remove(p)
			continue
		}
		age := time.Since(s.Created)
		if age > 72*time.Hour || (s.State != "accepted" && s.State != "done") {
			os.Remove(p)
			continue
		}
		if s.State == "accepted" && !isDir(filepath.Join(s.Base, partialDirName)) {
			// Its folder isn't here (another PC, or a different drive letter).
			// The sender offers it again and pieces that did arrive are reused.
			continue
		}
		s.files = map[int]*inFile{}
		s.decided = make(chan struct{})
		close(s.decided)
		if s.Keys == nil {
			s.Keys = map[int]string{}
		}
		if s.Finished == nil {
			s.Finished = map[int]bool{}
		}
		if s.Finals == nil {
			s.Finals = map[int]string{}
		}
		pd := filepath.Join(s.Base, partialDirName)
		for _, it := range s.Items {
			if it.Dir {
				continue
			}
			key := s.Keys[it.FID]
			f := &inFile{item: it, key: key, final: s.Finals[it.FID], part: filepath.Join(pd, key+".part"), meta: filepath.Join(pd, key+".json"), n: numChunks(it.Size)}
			f.bits = make([]byte, (f.n+7)/8)
			if s.Finished[it.FID] {
				f.done = true
			} else {
				var m partMeta
				if readJSONFile(f.meta, &m) == nil && len(m.Bits) == len(f.bits) {
					copy(f.bits, m.Bits)
					for i := 0; i < f.n; i++ {
						if f.bits[i/8]&(1<<(uint(i)%8)) != 0 {
							f.have++
						}
					}
				}
				r.partOwner[key] = s.SID
			}
			s.files[it.FID] = f
		}
		sp := &s
		r.sessions[s.SID] = sp
		if s.State == "accepted" {
			tr := r.newTransferLocked(sp)
			tr.State = StWaiting
			tr.Error = "Waiting for " + s.From.Name + " to reconnect"
			r.e.mu.Lock()
			if old := r.e.transfers[tr.ID]; old != nil {
				tr.Started = old.Started
			} else {
				r.e.order = append(r.e.order, tr.ID)
			}
			r.e.transfers[tr.ID] = tr
			r.e.mu.Unlock()
		}
	}
	r.cleanup()
}

// cleanup removes stale partial files (older than 7 days and not in use).
func (r *receiver) cleanup() {
	base := r.e.cfg.settings().DownloadDir
	pd := filepath.Join(base, partialDirName)
	ents, err := os.ReadDir(pd)
	if err != nil {
		return
	}
	r.mu.Lock()
	owned := map[string]bool{}
	for k := range r.partOwner {
		owned[k] = true
	}
	r.mu.Unlock()
	for _, de := range ents {
		name := de.Name()
		key := strings.TrimSuffix(strings.TrimSuffix(name, ".part"), ".json")
		if owned[key] {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		if time.Since(info.ModTime()) > 7*24*time.Hour {
			os.Remove(filepath.Join(pd, name))
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

func setMTime(p string, ms int64) {
	if ms <= 0 {
		return
	}
	t := time.UnixMilli(ms)
	_ = os.Chtimes(p, t, t)
}

func nearestDir(p string) string {
	for p != "" {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p
		}
		np := filepath.Dir(p)
		if np == p {
			break
		}
		p = np
	}
	return p
}

// ---------- engine-level helpers used by the interface ----------

// AcceptRequest accepts an incoming offer.
func (e *Engine) AcceptRequest(id string, trust bool) error { return e.rx.accept(id, trust) }

// DeclineRequest refuses an incoming offer.
func (e *Engine) DeclineRequest(id string) { e.rx.decline(id, "Declined") }

// SetTrusted marks a device as one of "my devices" (auto-accept).
func (e *Engine) SetTrusted(id string, trusted bool) {
	e.mu.Lock()
	p := e.peers[id]
	var cp Peer
	if p != nil {
		p.Trusted = trusted
		cp = *p
	}
	e.mu.Unlock()
	if p != nil {
		e.cfg.setTrusted(&cp, trusted)
		e.emitPeers()
	}
}

// Forget removes a remembered device.
func (e *Engine) Forget(id string) {
	e.mu.Lock()
	delete(e.peers, id)
	e.mu.Unlock()
	e.cfg.forget(id)
	e.emitPeers()
}
