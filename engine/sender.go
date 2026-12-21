package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

var (
	errDeclined = errors.New("declined")
	errReoffer  = errors.New("re-offer")
)

type permanentErr struct{ msg string }

type cancelledErr struct{ msg string }

func (c *cancelledErr) Error() string { return c.msg }

func (p *permanentErr) Error() string { return p.msg }

func permanent(format string, a ...interface{}) error {
	return &permanentErr{msg: fmt.Sprintf(format, a...)}
}

type outTransfer struct {
	e      *Engine
	t      *Transfer
	peerID string
	files  []sendFile
	text   string

	ctx    context.Context
	stop   context.CancelFunc
	sid    string
	lastOK atomic.Int64 // unix nanos

	pmu      sync.Mutex
	paused   bool
	resumeCh chan struct{}

	userCancel atomic.Bool
	left       []atomic.Int32 // chunks left per file
}

type chunkJob struct {
	fid int
	idx int
}

// Send starts sending to each target device. It returns the new transfer ids.
func (e *Engine) Send(targets []string, refs []SourceRef, text string) ([]string, error) {
	if len(targets) == 0 {
		return nil, errors.New("choose a device")
	}
	if len(refs) == 0 && text == "" {
		return nil, errors.New("nothing to send")
	}
	files, err := e.expand(refs)
	if err != nil {
		return nil, err
	}
	if len(refs) > 0 && len(files) == 0 {
		return nil, errors.New("those folders are empty")
	}
	var ids []string
	for _, id := range targets {
		p := e.peer(id)
		if p == nil {
			continue
		}
		e.markRecent(id)
		t := e.newOutTransfer(p, files, refs, text)
		e.addTransfer(t)
		e.startOut(t, p.ID, files, text)
		ids = append(ids, t.ID)
	}
	if len(ids) == 0 {
		return nil, errors.New("that device is no longer available")
	}
	return ids, nil
}

func (e *Engine) newOutTransfer(p *Peer, files []sendFile, refs []SourceRef, text string) *Transfer {
	items := make([]Item, len(files))
	tf := make([]TFile, 0, len(files))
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
	retry := true
	for _, r := range refs {
		if r.Kind == "blob" {
			retry = false
		}
	}
	return &Transfer{
		ID: "out-" + randID(8), Dir: "out", Kind: "lan", PeerID: p.ID, PeerName: p.Name, PeerPlatform: p.Platform,
		Title: title, Count: count, Total: total, State: StConnecting, Text: text, Started: time.Now(), Files: tf,
		Sources: refs, Retryable: retry,
	}
}

func (e *Engine) startOut(t *Transfer, peerID string, files []sendFile, text string) {
	ctx, stop := context.WithCancel(e.ctx)
	o := &outTransfer{e: e, t: t, peerID: peerID, files: files, text: text, ctx: ctx, stop: stop}
	o.left = make([]atomic.Int32, len(files))
	t.mu.Lock()
	t.ctrl = o
	t.mu.Unlock()
	go o.run()
}

// Retry restarts a failed outgoing transfer; already-received data is kept.
func (e *Engine) Retry(id string) error {
	t := e.getTransfer(id)
	if t == nil {
		return errors.New("not found")
	}
	t.mu.Lock()
	dir, state, refs, text, peerID := t.Dir, t.State, t.Sources, t.Text, t.PeerID
	t.mu.Unlock()
	if dir != "out" || !terminal(state) || state == StDone {
		return errors.New("nothing to retry")
	}
	files, err := e.expand(refs)
	if err != nil {
		return err
	}
	e.update(t, func(t *Transfer) {
		t.State = StConnecting
		t.Error = ""
		t.Finished = time.Time{}
		t.ActiveAt = time.Time{}
		t.doneBytes.Store(0)
		t.Started = time.Now()
		for i := range t.Files {
			t.Files[i].Done = false
		}
	})
	e.startOut(t, peerID, files, text)
	return nil
}

func (o *outTransfer) pause() {
	o.pmu.Lock()
	if !o.paused {
		o.paused = true
		o.resumeCh = make(chan struct{})
	}
	o.pmu.Unlock()
	o.e.update(o.t, func(t *Transfer) {
		if !terminal(t.State) {
			t.State = StPaused
		}
	})
}

func (o *outTransfer) resume() {
	o.pmu.Lock()
	if o.paused {
		o.paused = false
		close(o.resumeCh)
	}
	o.pmu.Unlock()
	o.lastOK.Store(time.Now().UnixNano())
	o.e.update(o.t, func(t *Transfer) {
		if t.State == StPaused {
			t.State = StActive
		}
	})
}

func (o *outTransfer) cancel() {
	o.userCancel.Store(true)
	o.stop()
	o.pmu.Lock()
	if o.paused {
		o.paused = false
		close(o.resumeCh)
	}
	o.pmu.Unlock()
	if sid := o.sid; sid != "" {
		go func() {
			if p := o.e.peer(o.peerID); p != nil {
				ctx, cancel := context.WithTimeout(o.e.ctx, 4*time.Second)
				defer cancel()
				_ = o.e.peerCall(ctx, p, "POST", "/api/cancel?sid="+url.QueryEscape(sid), nil, 0, nil)
			}
		}()
	}
	o.e.update(o.t, func(t *Transfer) { t.State = StCancelled; t.Error = "" })
}

func (o *outTransfer) waitIfPaused() bool {
	o.pmu.Lock()
	if !o.paused {
		o.pmu.Unlock()
		return true
	}
	ch := o.resumeCh
	o.pmu.Unlock()
	select {
	case <-ch:
		return o.ctx.Err() == nil
	case <-o.ctx.Done():
		return false
	}
}

func (o *outTransfer) setState(state, msg string) {
	o.e.update(o.t, func(t *Transfer) {
		if terminal(t.State) {
			return
		}
		if t.State == StPaused && !terminal(state) {
			return
		}
		t.State = state
		t.Error = msg
	})
}

func (o *outTransfer) run() {
	defer func() {
		if r := recover(); r != nil {
			o.fail(fmt.Sprintf("internal error: %v", r))
		}
	}()
	o.lastOK.Store(time.Now().UnixNano())
	backoff := time.Second
	for {
		err := o.attempt()
		if o.userCancel.Load() || o.ctx.Err() != nil {
			return
		}
		if err == nil {
			o.e.update(o.t, func(t *Transfer) {
				t.State = StDone
				t.Error = ""
				t.Verified = len(o.files) > 0
				for i := range t.Files {
					t.Files[i].Done = true
				}
			})
			return
		}
		if errors.Is(err, errDeclined) {
			o.e.update(o.t, func(t *Transfer) { t.State = StDeclined; t.Error = "" })
			return
		}
		var ce *cancelledErr
		if errors.As(err, &ce) {
			o.e.update(o.t, func(t *Transfer) { t.State = StCancelled; t.Error = ce.msg })
			return
		}
		var pe *permanentErr
		if errors.As(err, &pe) {
			o.fail(pe.msg)
			return
		}
		if errors.Is(err, errReoffer) {
			continue
		}
		since := time.Since(time.Unix(0, o.lastOK.Load()))
		if since > 10*time.Minute {
			o.fail("Couldn't reach " + o.t.PeerName + ". Tap Retry when it's back.")
			return
		}
		o.setState(StConnecting, "Reconnecting…")
		select {
		case <-time.After(backoff):
		case <-o.ctx.Done():
			return
		}
		if backoff < 5*time.Second {
			backoff *= 2
		}
	}
}

func (o *outTransfer) fail(msg string) {
	o.e.update(o.t, func(t *Transfer) {
		if terminal(t.State) {
			return
		}
		t.State = StFailed
		t.Error = msg
	})
}

// peerNow returns the latest known address for the target.
func (o *outTransfer) peerNow() (*Peer, error) {
	p := o.e.peer(o.peerID)
	if p == nil || p.Addr == "" {
		o.setState(StConnecting, "Looking for "+o.t.PeerName+"…")
		go o.e.Scan()
		return nil, errors.New("device not found yet")
	}
	return p, nil
}

func (o *outTransfer) attempt() error {
	p, err := o.peerNow()
	if err != nil {
		return err
	}
	if !p.Online {
		o.setState(StConnecting, "Looking for "+p.Name+"…")
		if _, err := o.e.hello(p.Addr, p.FP); err != nil {
			go o.e.Scan()
			return err
		}
		p, _ = o.peerNow()
	}
	items := make([]Item, len(o.files))
	for i, f := range o.files {
		items[i] = f.item
	}
	req := offerReq{From: o.e.Info(), XID: o.t.ID, Items: items, Text: o.text}
	body, _ := json.Marshal(req)
	var resp offerResp
	ctx, cancel := context.WithTimeout(o.ctx, 30*time.Second)
	err = o.e.peerCall(ctx, p, "POST", "/api/offer", bytes.NewReader(body), int64(len(body)), &resp)
	cancel()
	if err != nil {
		if c := statusCode(err); c == 400 || c == 403 {
			return permanent("%s refused: %v", p.Name, err)
		}
		return err
	}
	o.sid = resp.SID
	o.lastOK.Store(time.Now().UnixNano())
	for resp.State == "pending" {
		o.setState(StWaiting, "Waiting for "+p.Name+" to accept")
		ctx, cancel := context.WithTimeout(o.ctx, 40*time.Second)
		var r2 offerResp
		err := o.e.peerCall(ctx, p, "GET", "/api/offer?wait=25&sid="+url.QueryEscape(resp.SID), nil, 0, &r2)
		cancel()
		if err != nil {
			if statusCode(err) == 404 {
				return errReoffer
			}
			return err
		}
		o.lastOK.Store(time.Now().UnixNano())
		resp = r2
	}
	switch resp.State {
	case "declined":
		if resp.Error == "No response" {
			return permanent("%s didn't respond", p.Name)
		}
		if resp.Error != "" && resp.Error != "Declined" {
			return permanent("%s", resp.Error)
		}
		return errDeclined
	case "cancelled":
		return &cancelledErr{msg: "Cancelled by " + p.Name}
	case "failed":
		return permanent("%s couldn't receive: %s", p.Name, resp.Error)
	case "accepted", "done":
	default:
		return permanent("Unexpected answer from %s", p.Name)
	}
	if len(o.files) == 0 {
		return nil // message delivered
	}
	for round := 0; round < 4; round++ {
		jobs := o.jobsFrom(resp.Files, round == 0)
		if len(jobs) == 0 {
			return nil
		}
		o.setState(StActive, "")
		if err := o.pump(jobs); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(o.ctx, 30*time.Second)
		var fin offerResp
		err := o.e.peerCall(ctx, p, "POST", "/api/finish?sid="+url.QueryEscape(o.sid), nil, 0, &fin)
		cancel()
		if err != nil {
			if statusCode(err) == 404 {
				return errReoffer
			}
			return err
		}
		if fin.State == "cancelled" {
			return &cancelledErr{msg: "Cancelled by " + p.Name}
		}
		resp = fin
		if fin.State == "done" {
			return nil
		}
	}
	return permanent("%s didn't confirm the files", p.Name)
}

func (o *outTransfer) jobsFrom(st []fileStatus, first bool) []chunkJob {
	var jobs []chunkJob
	var missingBytes int64
	byFID := map[int]fileStatus{}
	for _, s := range st {
		byFID[s.FID] = s
	}
	var total int64
	for _, f := range o.files {
		if f.item.Dir {
			continue
		}
		total += f.item.Size
		s, ok := byFID[f.item.FID]
		if !ok || s.Done {
			o.left[f.item.FID].Store(0)
			continue
		}
		idx := fromRanges(s.Missing)
		o.left[f.item.FID].Store(int32(len(idx)))
		for _, i := range idx {
			if i < 0 || i >= numChunks(f.item.Size) {
				continue
			}
			jobs = append(jobs, chunkJob{fid: f.item.FID, idx: i})
			missingBytes += int64(chunkLen(f.item.Size, i))
		}
	}
	already := total - missingBytes
	o.t.doneBytes.Store(already)
	o.e.update(o.t, func(t *Transfer) {
		if first && t.Resumed == 0 && already > 0 {
			t.Resumed = already
		}
		doneSet := map[string]bool{}
		for _, f := range o.files {
			if !f.item.Dir && o.left[f.item.FID].Load() == 0 {
				doneSet[f.item.Rel] = true
			}
		}
		for i := range t.Files {
			t.Files[i].Done = doneSet[t.Files[i].Name]
		}
	})
	return jobs
}

// pump sends chunks with several connections at once.
func (o *outTransfer) pump(jobs []chunkJob) error {
	ctx, cancel := context.WithCancel(o.ctx)
	defer cancel()
	ch := make(chan chunkJob, len(jobs))
	for _, j := range jobs {
		ch <- j
	}
	close(ch)
	var once sync.Once
	var firstErr error
	failWith := func(err error) {
		once.Do(func() {
			firstErr = err
			cancel()
		})
	}
	workers := o.e.opt.Workers
	if workers > len(jobs) {
		workers = len(jobs)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bp := getBuf()
			defer putBuf(bp)
			for j := range ch {
				if err := o.sendWithRetry(ctx, j, *bp); err != nil {
					failWith(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return o.ctx.Err()
}

func (o *outTransfer) sendWithRetry(ctx context.Context, j chunkJob, buf []byte) error {
	f := o.files[j.fid]
	n := chunkLen(f.item.Size, j.idx)
	data := buf[:n]
	if _, err := f.src.ReadAt(data, int64(j.idx)*ChunkSize); err != nil {
		return permanent("Couldn't read %s: %v", f.item.Rel, err)
	}
	crc := crc32c(data)
	path := "/api/chunk?sid=" + url.QueryEscape(o.sid) + "&fid=" + strconv.Itoa(j.fid) + "&i=" + strconv.Itoa(j.idx) + "&crc=" + strconv.FormatUint(uint64(crc), 16)
	backoff := 300 * time.Millisecond
	bad := 0
	for {
		if !o.waitIfPaused() {
			return context.Canceled
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p, err := o.peerNow()
		if err != nil {
			return err
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err = o.e.peerCall(cctx, p, "PUT", path, bytes.NewReader(data), int64(n), nil)
		cancel()
		if err == nil {
			o.lastOK.Store(time.Now().UnixNano())
			o.t.doneBytes.Add(int64(n))
			if o.left[j.fid].Add(-1) == 0 {
				o.e.update(o.t, func(t *Transfer) {
					for i := range t.Files {
						if t.Files[i].Name == f.item.Rel {
							t.Files[i].Done = true
							break
						}
					}
				})
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch statusCode(err) {
		case 410:
			return &cancelledErr{msg: err.Error()}
		case 404:
			return errReoffer
		case 507:
			return permanent("%s ran out of storage space", o.t.PeerName)
		case 422:
			bad++
			if bad > 5 {
				return permanent("Data kept getting damaged on the way — check the network")
			}
			continue
		case 400, 403, 409:
			return permanent("%s rejected the data: %v", o.t.PeerName, err)
		}
		if time.Since(time.Unix(0, o.lastOK.Load())) > 90*time.Second {
			return err // let the outer loop reconnect (and re-find the device)
		}
		o.setState(StConnecting, "Connection dropped — retrying…")
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
		if backoff < 4*time.Second {
			backoff *= 2
		}
		// The device may have a new address; nudge discovery.
		if p2 := o.e.peer(o.peerID); p2 != nil && !p2.Online {
			go o.e.hello(p2.Addr, p2.FP)
		}
		o.setState(StActive, "")
	}
}

func (e *Engine) markRecent(id string) {
	e.mu.Lock()
	p := e.peers[id]
	if p == nil || p.Recent {
		e.mu.Unlock()
		return
	}
	p.Recent = true
	cp := *p
	e.mu.Unlock()
	e.cfg.remember(&cp)
}
