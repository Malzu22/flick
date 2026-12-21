package engine

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Malzu22/flick/third_party/wormhole/wormhole"
)

// Code transfers work across the internet using the open magic-wormhole
// protocol: a short code, end-to-end encryption (PAKE), direct connection
// when possible and a relay otherwise.

type codeCtrl struct {
	e      *Engine
	t      *Transfer
	stopFn context.CancelFunc
}

func (c *codeCtrl) pause()  {}
func (c *codeCtrl) resume() {}
func (c *codeCtrl) cancel() {
	c.stopFn()
	c.e.update(c.t, func(t *Transfer) {
		if !terminal(t.State) {
			t.State = StCancelled
		}
	})
}

func (e *Engine) wormholeClient() *wormhole.Client {
	s := e.cfg.settings()
	return &wormhole.Client{
		RendezvousURL:             s.RendezvousURL,
		TransitRelayAddress:       s.TransitRelay,
		PassPhraseComponentLength: 2,
	}
}

// SendCode starts a code transfer; the code appears on the transfer.
func (e *Engine) SendCode(refs []SourceRef, text string) (string, error) {
	files, err := e.expand(refs)
	if err != nil {
		return "", err
	}
	if len(files) == 0 && strings.TrimSpace(text) == "" {
		return "", errors.New("nothing to send")
	}
	items := make([]Item, len(files))
	tf := []TFile{}
	var total int64
	for i, f := range files {
		items[i] = f.item
		if !f.item.Dir {
			total += f.item.Size
			tf = append(tf, TFile{Name: f.item.Rel, Size: f.item.Size})
		}
	}
	title, count, _ := titleFor(items)
	if len(files) == 0 {
		title = "Message"
	}
	ctx, cancel := context.WithCancel(e.ctx)
	t := &Transfer{
		ID: "code-" + randID(8), Dir: "out", Kind: "code", Title: title, Count: count, Total: total,
		State: StPreparing, Started: time.Now(), Files: tf, Text: text,
	}
	t.ctrl = &codeCtrl{e: e, t: t, stopFn: cancel}
	e.addTransfer(t)
	go e.runSendCode(ctx, t, files, text)
	return t.ID, nil
}

func (e *Engine) runSendCode(ctx context.Context, t *Transfer, files []sendFile, text string) {
	c := e.wormholeClient()
	progress := wormhole.WithProgress(func(sent, total int64) {
		t.doneBytes.Store(sent)
		t.mu.Lock()
		if t.State == StWaiting {
			t.State = StActive
		}
		if total > 0 {
			t.Total = total
		}
		t.dirty = true
		t.mu.Unlock()
	})
	var code string
	var res chan wormhole.SendResult
	var err error
	var real []sendFile
	for _, f := range files {
		if !f.item.Dir {
			real = append(real, f)
		}
	}
	switch {
	case len(files) == 0:
		code, res, err = c.SendText(ctx, text)
	case len(real) == 1 && !strings.Contains(real[0].item.Rel, "/") && len(files) == 1:
		f := real[0]
		code, res, err = c.SendFile(ctx, path.Base(f.item.Rel), newSeekBuffered(f.src, f.item.Size), progress)
	default:
		dirName := "Flick files"
		tops := map[string]bool{}
		for _, f := range files {
			tops[firstSeg(f.item.Rel)] = true
		}
		single := ""
		if len(tops) == 1 {
			for k := range tops {
				single = k
			}
		}
		var entries []wormhole.DirectoryEntry
		for _, f := range real {
			f := f
			rel := f.item.Rel
			if single != "" {
				dirName = single
			} else {
				rel = dirName + "/" + rel
			}
			entries = append(entries, wormhole.DirectoryEntry{
				Path: rel,
				Mode: 0o644,
				Reader: func() (io.ReadCloser, error) {
					return io.NopCloser(newSeekBuffered(f.src, f.item.Size)), nil
				},
			})
		}
		if len(entries) == 0 {
			err = errors.New("those folders are empty")
			break
		}
		code, res, err = c.SendDirectory(ctx, cleanComponent(dirName), entries, progress)
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		e.update(t, func(t *Transfer) { t.State = StFailed; t.Error = friendlyNetErr(err) })
		return
	}
	e.update(t, func(t *Transfer) { t.State = StWaiting; t.Code = code })
	go func() { // codes expire after an hour
		select {
		case <-time.After(time.Hour):
			t.mu.Lock()
			waiting := t.State == StWaiting
			t.mu.Unlock()
			if waiting {
				e.update(t, func(t *Transfer) { t.State = StFailed; t.Error = "The code expired" })
				if c, ok := t.ctrl.(*codeCtrl); ok {
					c.stopFn()
				}
			}
		case <-ctx.Done():
		}
	}()
	select {
	case r := <-res:
		if r.Error != nil {
			if ctx.Err() != nil {
				return
			}
			e.update(t, func(t *Transfer) { t.State = StFailed; t.Error = friendlyNetErr(r.Error) })
			return
		}
		e.update(t, func(t *Transfer) { t.State = StDone; t.Verified = len(files) > 0 })
	case <-ctx.Done():
	}
}

// ReceiveCode fetches whatever was sent with code.
func (e *Engine) ReceiveCode(code string) (string, error) {
	code = strings.TrimSpace(strings.ToLower(code))
	code = strings.Join(strings.Fields(code), "-")
	if code == "" || !strings.Contains(code, "-") {
		return "", errors.New("enter the code shown on the other device (like 7-guitar-sunset)")
	}
	ctx, cancel := context.WithCancel(e.ctx)
	t := &Transfer{ID: "code-" + randID(8), Dir: "in", Kind: "code", Title: "Code " + code, State: StConnecting, Started: time.Now(), Code: code}
	t.ctrl = &codeCtrl{e: e, t: t, stopFn: cancel}
	e.addTransfer(t)
	go e.runReceiveCode(ctx, t, code)
	return t.ID, nil
}

type countWriter struct {
	w io.Writer
	t *Transfer
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.t.doneBytes.Add(int64(n))
	return n, err
}

func (e *Engine) runReceiveCode(ctx context.Context, t *Transfer, code string) {
	fail := func(err error) {
		if ctx.Err() != nil {
			return
		}
		e.update(t, func(t *Transfer) { t.State = StFailed; t.Error = friendlyNetErr(err) })
	}
	c := e.wormholeClient()
	rctx, rcancel := context.WithCancel(ctx)
	defer rcancel()
	expired := false
	timer := time.AfterFunc(2*time.Minute, func() { expired = true; rcancel() })
	msg, err := c.Receive(rctx, code)
	timer.Stop()
	if err != nil {
		if expired {
			err = errors.New("nobody is sending with that code — it may have expired")
		}
		fail(err)
		return
	}
	base := e.cfg.settings().DownloadDir
	if err := os.MkdirAll(base, 0o755); err != nil {
		fail(err)
		return
	}
	switch msg.Type {
	case wormhole.TransferText:
		b, err := io.ReadAll(io.LimitReader(msg, 1<<20))
		if err != nil {
			fail(err)
			return
		}
		e.update(t, func(t *Transfer) { t.State = StDone; t.Title = "Message"; t.Text = string(b) })
		e.toast("text", "Message received")
		return
	case wormhole.TransferFile, wormhole.TransferDirectory:
	default:
		_ = msg.Reject()
		fail(errors.New("unsupported transfer type"))
		return
	}
	need := msg.TransferBytes64
	if msg.Type == wormhole.TransferDirectory && msg.UncompressedBytes64 > 0 {
		need += msg.UncompressedBytes64
	}
	if free, err := diskFree(base); err == nil && free > 0 && free < need+(32<<20) {
		_ = msg.Reject()
		fail(fmt.Errorf("not enough storage space (needs %s)", humanSize(need)))
		return
	}
	name := cleanComponent(msg.Name)
	e.update(t, func(t *Transfer) {
		t.State = StActive
		t.Title = name
		t.Total = msg.TransferBytes64
		t.Count = int(msg.FileCount)
		if t.Count == 0 {
			t.Count = 1
		}
	})
	pd := filepath.Join(base, partialDirName)
	_ = os.MkdirAll(pd, 0o755)
	hidePath(pd)
	tmp := filepath.Join(pd, "code-"+randID(6)+".part")
	out, err := os.Create(tmp)
	if err != nil {
		fail(err)
		return
	}
	_, err = io.Copy(&countWriter{w: out, t: t}, msg)
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		fail(err)
		return
	}
	var final string
	if msg.Type == wormhole.TransferFile {
		final = uniquePath(filepath.Join(base, name), nil)
		if err := os.Rename(tmp, final); err != nil {
			if err := copyFile(tmp, final); err != nil {
				os.Remove(tmp)
				fail(err)
				return
			}
			os.Remove(tmp)
		}
		if h := e.opt.Hooks; h != nil {
			h.FileReceived(final)
		}
	} else {
		final = uniquePath(filepath.Join(base, name), nil)
		files, err := unzipTo(tmp, final, e.opt.Hooks)
		os.Remove(tmp)
		if err != nil {
			fail(err)
			return
		}
		e.update(t, func(t *Transfer) { t.Files = files })
	}
	e.update(t, func(t *Transfer) { t.State = StDone; t.SavedTo = final; t.Verified = true })
	e.toast("ok", "Received "+name)
}

func unzipTo(zipPath, dest string, hooks Hooks) ([]TFile, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}
	var out []TFile
	for _, zf := range zr.File {
		segs, err := cleanRel(zf.Name)
		if err != nil {
			continue
		}
		target := filepath.Join(append([]string{dest}, segs...)...)
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) {
			continue // zip slip
		}
		if zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/") {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, err
		}
		w, err := os.Create(target)
		if err != nil {
			rc.Close()
			return nil, err
		}
		_, err = io.Copy(w, rc)
		rc.Close()
		w.Close()
		if err != nil {
			return nil, err
		}
		if !zf.Modified.IsZero() {
			_ = os.Chtimes(target, zf.Modified, zf.Modified)
		}
		if len(out) < 400 {
			out = append(out, TFile{Name: strings.Join(segs, "/"), Size: int64(zf.UncompressedSize64), Done: true, Path: target})
		}
		if hooks != nil {
			hooks.FileReceived(target)
		}
	}
	return out, nil
}

func friendlyNetErr(err error) string {
	if err == nil {
		return ""
	}
	m := err.Error()
	l := strings.ToLower(m)
	switch {
	case strings.Contains(l, "nobody is sending"):
		return m
	case strings.Contains(l, "no such host") || strings.Contains(l, "dial") || strings.Contains(l, "network is unreachable"):
		return "No internet connection (sending with a code needs internet)"
	case strings.Contains(l, "nameplate") || strings.Contains(l, "crowded") || strings.Contains(l, "bad code") || strings.Contains(l, "decrypt"):
		return "That code didn't work — check it and try again"
	case strings.Contains(l, "transfer rejected") || strings.Contains(l, "rejected"):
		return "The other side declined"
	}
	return m
}
