package engine

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Hooks lets a native shell (Android / iOS) plug in platform features.
type Hooks interface {
	OpenFD(uri string) int64
	FileReceived(path string)
	Notify(title, body string)
}

// Options configure an engine.
type Options struct {
	DataDir     string
	SettingsDir string // where settings.json lives; default DataDir
	// Portable use: PortableRoot is the program's folder (saved paths inside it
	// are kept relative) and PCKey identifies the computer it's running on.
	PortableRoot string
	PCKey        string
	Installed    bool // from an app store rather than run as a loose file
	DownloadDir  string
	DeviceName   string
	Platform     string
	Model        string
	Port         int // LAN port; 0 = default
	UIPort       int // 0 = random
	UIAddr       string
	NoUDP        bool // iOS: no multicast without a special entitlement
	Workers      int
	Desktop      bool // native dialogs, open/reveal
	Hooks        Hooks
	// Addresses lists this device's network addresses ("ip/prefix" per line)
	// where programs may not look them up themselves (Android).
	Addresses func() string
	Logf      func(format string, args ...interface{})
	// OnShow is called when a second launch asks this one to show its window.
	OnShow func()
	// OnQuit is called when the interface asks to quit.
	OnQuit func()
}

// Engine runs everything.
type Engine struct {
	opt  Options
	cfg  *config
	cert tls.Certificate
	fp   string
	id   string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.Mutex
	peers     map[string]*Peer
	transfers map[string]*Transfer
	order     []string
	requests  map[string]*Request

	subsMu sync.Mutex
	subs   map[chan []byte]struct{}
	uiSeen time.Time

	lanLn   net.Listener
	lanSrv  *http.Server
	lanPort int
	uiLn    net.Listener
	uiSrv   *http.Server
	uiToken string
	udp     *net.UDPConn

	trMu       sync.Mutex
	transports map[string]*http.Transport
	helloTr    *http.Transport

	rx *receiver

	blobs *blobBridge

	histDirty chan struct{}
	scanMu    sync.Mutex
	scanning  bool
}

// New creates an engine; call Start to run it.
func New(opt Options) (*Engine, error) {
	if opt.DataDir == "" {
		return nil, errors.New("no data folder")
	}
	if err := os.MkdirAll(opt.DataDir, 0o700); err != nil {
		return nil, err
	}
	if opt.Logf == nil {
		opt.Logf = log.Printf
	}
	if opt.Workers <= 0 {
		opt.Workers = 6
	}
	if opt.Port == 0 {
		opt.Port = DefaultPort
	}
	if opt.UIAddr == "" {
		opt.UIAddr = "127.0.0.1"
	}
	if opt.DeviceName == "" {
		h, _ := os.Hostname()
		opt.DeviceName = h
	}
	if opt.DeviceName == "" {
		opt.DeviceName = "My device"
	}
	if opt.SettingsDir == "" {
		opt.SettingsDir = opt.DataDir
	}
	home, _ := os.UserHomeDir()
	stdDownload := filepath.Join(home, "Downloads", "Flick")
	if opt.DownloadDir == "" {
		opt.DownloadDir = stdDownload
	}
	if opt.Addresses != nil {
		useSystemAddresses(opt.Addresses)
	}
	cert, fp, err := loadIdentity(opt.DataDir)
	if err != nil {
		return nil, fmt.Errorf("device identity: %w", err)
	}
	e := &Engine{
		opt:        opt,
		cert:       cert,
		fp:         fp,
		id:         idFromFP(fp),
		peers:      map[string]*Peer{},
		transfers:  map[string]*Transfer{},
		requests:   map[string]*Request{},
		subs:       map[chan []byte]struct{}{},
		transports: map[string]*http.Transport{},
		histDirty:  make(chan struct{}, 1),
		uiToken:    randID(16),
	}
	e.cfg = loadConfig(&opt, stdDownload)
	e.blobs = newBlobBridge(e)
	return e, nil
}

func (e *Engine) logf(f string, a ...interface{}) { e.opt.Logf("flick: "+f, a...) }

// Start opens the network listeners and background loops.
func (e *Engine) Start() error {
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.loadHistory()
	for _, k := range e.cfg.known() {
		if k.ID == e.id {
			continue // this device, remembered by another PC using the same folder
		}
		p := &Peer{DeviceInfo: k.DeviceInfo, Addr: k.Addr, Trusted: k.Trusted, Manual: k.Manual, Recent: k.Recent}
		if k.Seen > 0 {
			p.LastSeen = time.UnixMilli(k.Seen)
		}
		e.peers[p.ID] = p
	}
	rx, err := newReceiver(e)
	if err != nil {
		return err
	}
	e.rx = rx
	if err := e.startLAN(); err != nil {
		return err
	}
	if err := e.startUI(); err != nil {
		return err
	}
	e.startDiscovery()
	e.wg.Add(2)
	go e.tickLoop()
	go e.historyLoop()
	e.logf("started id=%s lan=%d ui=%s", e.id, e.lanPort, e.UIURL())
	return nil
}

// Stop shuts everything down.
func (e *Engine) Stop() {
	if e.cancel == nil {
		return
	}
	e.cancel()
	e.mu.Lock()
	for _, t := range e.transfers {
		if t.ctrl != nil && !terminal(t.State) && t.Dir == "out" {
			t.ctrl.pause()
		}
	}
	e.mu.Unlock()
	if e.lanSrv != nil {
		_ = e.lanSrv.Close()
	}
	if e.uiSrv != nil {
		_ = e.uiSrv.Close()
	}
	if e.udp != nil {
		_ = e.udp.Close()
	}
	if e.rx != nil {
		e.rx.shutdown()
	}
	e.saveHistory()
}

// RestartNetwork re-opens sockets (used by iOS after returning to the foreground).
func (e *Engine) RestartNetwork() {
	if e.lanSrv != nil {
		_ = e.lanSrv.Close()
	}
	if e.udp != nil {
		_ = e.udp.Close()
		e.udp = nil
	}
	if err := e.startLAN(); err != nil {
		e.logf("restart lan: %v", err)
	}
	if e.uiLn != nil {
		if c, err := net.DialTimeout("tcp", e.uiLn.Addr().String(), time.Second); err == nil {
			c.Close()
		} else {
			_ = e.uiSrv.Close()
			if err := e.startUIOn(e.uiLn.Addr().(*net.TCPAddr).Port); err != nil {
				e.logf("restart ui: %v", err)
			}
		}
	}
	e.startDiscovery()
}

// UIURL is the address of the local interface (includes the access token).
func (e *Engine) UIURL() string {
	if e.uiLn == nil {
		return ""
	}
	return "http://" + e.uiLn.Addr().String() + "/?t=" + e.uiToken
}

// UIPort returns the port the local interface listens on.
func (e *Engine) UIPort() int {
	if e.uiLn == nil {
		return 0
	}
	return e.uiLn.Addr().(*net.TCPAddr).Port
}

// Info describes this device.
func (e *Engine) Info() DeviceInfo {
	s := e.cfg.settings()
	return DeviceInfo{
		ID: e.id, Name: s.Name, Platform: e.opt.Platform, Model: e.opt.Model,
		Port: e.lanPort, FP: e.fp, Version: AppVersion, Proto: ProtoVersion,
	}
}

// ActiveTransfers counts transfers still running.
func (e *Engine) ActiveTransfers() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, t := range e.transfers {
		t.mu.Lock()
		if !terminal(t.State) && t.State != StPaused {
			n++
		}
		t.mu.Unlock()
	}
	return n
}

// UIClients is the number of open interface connections.
func (e *Engine) UIClients() (int, time.Time) {
	e.subsMu.Lock()
	defer e.subsMu.Unlock()
	return len(e.subs), e.uiSeen
}

// KeepRunning reports the user's background setting.
func (e *Engine) KeepRunning() bool { return e.cfg.settings().KeepRunning }

// ---------- events ----------

func (e *Engine) emit(ev Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	e.subsMu.Lock()
	for ch := range e.subs {
		select {
		case ch <- b:
		default: // slow client; it will resync
		}
	}
	e.subsMu.Unlock()
}

func (e *Engine) subscribe() chan []byte {
	ch := make(chan []byte, 512)
	e.subsMu.Lock()
	e.subs[ch] = struct{}{}
	e.uiSeen = time.Now()
	e.subsMu.Unlock()
	return ch
}

func (e *Engine) unsubscribe(ch chan []byte) {
	e.subsMu.Lock()
	delete(e.subs, ch)
	e.uiSeen = time.Now()
	e.subsMu.Unlock()
}

func (e *Engine) toast(level, msg string) { e.emit(Event{T: "toast", Level: level, Msg: msg}) }

// ---------- peers ----------

func (e *Engine) peerList() []*Peer {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	out := make([]*Peer, 0, len(e.peers))
	for _, p := range e.peers {
		cp := *p
		cp.Online = now.Sub(p.LastSeen) < 45*time.Second
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		if out[i].Trusted != out[j].Trusted {
			return out[i].Trusted
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (e *Engine) emitPeers() { e.emit(Event{T: "peers", Peers: e.peerList()}) }

func (e *Engine) peer(id string) *Peer {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.peers[id]; p != nil {
		cp := *p
		cp.Online = time.Since(p.LastSeen) < 45*time.Second
		return &cp
	}
	return nil
}

// seen records a sighting of a device. viaUDP marks discovery packets.
func (e *Engine) seen(info DeviceInfo, ip string, viaUDP bool) {
	if info.ID == "" || info.ID == e.id || info.Port <= 0 || info.Port > 65535 {
		return
	}
	if info.Name == "" || len(info.Name) > 80 || !isPrintableName(info.Name) {
		info.Name = "Unknown device"
	}
	addr := net.JoinHostPort(ip, strconv.Itoa(info.Port))
	e.mu.Lock()
	p := e.peers[info.ID]
	isNew := p == nil
	wasOnline := false
	if p == nil {
		p = &Peer{}
		e.peers[info.ID] = p
	} else {
		wasOnline = time.Since(p.LastSeen) < 45*time.Second
		if p.FP != "" && info.FP != p.FP {
			// Same short id, different key: treat as a new identity.
			p.Trusted = false
		}
	}
	changed := isNew || !wasOnline || p.Name != info.Name || p.Addr != addr
	p.DeviceInfo = info
	p.Addr = addr
	p.LastSeen = time.Now()
	if viaUDP {
		p.udpSeen = time.Now()
	}
	cp := *p
	e.mu.Unlock()
	if cp.Trusted || cp.Manual || cp.Recent {
		if changed {
			e.cfg.remember(&cp)
		}
	}
	if changed {
		e.emitPeers()
	}
}

// ---------- transfers ----------

func (e *Engine) addTransfer(t *Transfer) {
	e.mu.Lock()
	if _, ok := e.transfers[t.ID]; !ok {
		e.order = append(e.order, t.ID)
	}
	e.transfers[t.ID] = t
	e.mu.Unlock()
	e.emit(Event{T: "transfer", Transfer: t.view()})
	e.markHistoryDirty()
}

func (e *Engine) getTransfer(id string) *Transfer {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.transfers[id]
}

// touch marks a transfer as changed; the ticker sends the update.
func (e *Engine) touch(t *Transfer) {
	t.mu.Lock()
	t.dirty = true
	t.mu.Unlock()
}

// update changes a transfer and pushes it immediately.
func (e *Engine) update(t *Transfer, fn func(t *Transfer)) {
	t.mu.Lock()
	fn(t)
	if terminal(t.State) && t.Finished.IsZero() {
		t.Finished = time.Now()
		t.Speed = 0
	}
	v := t.viewLocked()
	t.dirty = false
	t.mu.Unlock()
	e.emit(Event{T: "transfer", Transfer: v})
	if terminal(v.State) {
		e.markHistoryDirty()
	}
}

func (e *Engine) transferList() []*Transfer {
	e.mu.Lock()
	ids := append([]string(nil), e.order...)
	m := e.transfers
	out := make([]*Transfer, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		if t := m[ids[i]]; t != nil {
			out = append(out, t)
		}
	}
	e.mu.Unlock()
	views := make([]*Transfer, len(out))
	for i, t := range out {
		views[i] = t.view()
	}
	return views
}

func (e *Engine) tickLoop() {
	defer e.wg.Done()
	tk := time.NewTicker(400 * time.Millisecond)
	defer tk.Stop()
	peerTick := 0
	for {
		select {
		case <-e.ctx.Done():
			return
		case now := <-tk.C:
			e.mu.Lock()
			list := make([]*Transfer, 0, len(e.transfers))
			for _, t := range e.transfers {
				list = append(list, t)
			}
			e.mu.Unlock()
			for _, t := range list {
				t.mu.Lock()
				if terminal(t.State) {
					t.mu.Unlock()
					continue
				}
				cur := t.doneBytes.Load()
				if !t.lastTick.IsZero() {
					dt := now.Sub(t.lastTick).Seconds()
					if dt > 0 {
						inst := float64(cur-t.lastBytes) / dt
						if t.State == StPaused || t.State == StWaiting || t.State == StConnecting {
							inst = 0
						}
						if t.Speed == 0 {
							t.Speed = inst
						} else {
							t.Speed = t.Speed*0.75 + inst*0.25
						}
						if t.Speed < 1 {
							t.Speed = 0
						}
					}
				}
				changed := cur != t.lastBytes || t.dirty || t.Speed > 0
				t.lastBytes, t.lastTick = cur, now
				var v *Transfer
				if changed {
					v = t.viewLocked()
					t.dirty = false
				}
				t.mu.Unlock()
				if v != nil {
					e.emit(Event{T: "transfer", Transfer: v})
				}
			}
			peerTick++
			if peerTick%25 == 0 { // ~10s: refresh online flags, save progress
				e.emitPeers()
				if e.ActiveTransfers() > 0 {
					e.markHistoryDirty()
				}
			}
		}
	}
}

// ---------- history ----------

func (e *Engine) markHistoryDirty() {
	select {
	case e.histDirty <- struct{}{}:
	default:
	}
}

func (e *Engine) historyLoop() {
	defer e.wg.Done()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-e.histDirty:
			time.Sleep(150 * time.Millisecond)
			e.saveHistory()
		}
	}
}

func (e *Engine) saveHistory() {
	list := e.transferList()
	keep := make([]*Transfer, 0, len(list))
	for _, t := range list {
		// finished ones, plus running ones so they can be retried after a crash
		if terminal(t.State) || (t.Dir == "out" && t.Kind == "lan") {
			keep = append(keep, t)
		}
		if len(keep) >= 300 {
			break
		}
	}
	_ = writeJSONFile(filepath.Join(e.opt.DataDir, "history.json"), keep)
}

func (e *Engine) loadHistory() {
	var list []*Transfer
	if err := readJSONFile(filepath.Join(e.opt.DataDir, "history.json"), &list); err != nil {
		return
	}
	for i := len(list) - 1; i >= 0; i-- {
		t := list[i]
		if t == nil || t.ID == "" {
			continue
		}
		t.doneBytes.Store(t.Done)
		if !terminal(t.State) {
			t.State = StFailed
			t.Error = "Interrupted — Flick was closed"
			if t.Kind == "code" {
				t.Retryable = false
			}
		}
		t.Speed = 0
		e.transfers[t.ID] = t
		e.order = append(e.order, t.ID)
	}
}

func (e *Engine) clearHistory() {
	e.mu.Lock()
	var keep []string
	for _, id := range e.order {
		t := e.transfers[id]
		if t == nil {
			continue
		}
		t.mu.Lock()
		term := terminal(t.State)
		t.mu.Unlock()
		if term {
			delete(e.transfers, id)
		} else {
			keep = append(keep, id)
		}
	}
	e.order = keep
	e.mu.Unlock()
	e.saveHistory()
	e.emit(Event{T: "reset"})
}

func (e *Engine) removeTransfer(id string) {
	e.mu.Lock()
	t := e.transfers[id]
	if t != nil {
		t.mu.Lock()
		term := terminal(t.State)
		t.mu.Unlock()
		if !term {
			e.mu.Unlock()
			return
		}
		delete(e.transfers, id)
		for i, x := range e.order {
			if x == id {
				e.order = append(e.order[:i], e.order[i+1:]...)
				break
			}
		}
	}
	e.mu.Unlock()
	e.markHistoryDirty()
	e.emit(Event{T: "removed", ID: id})
}

// SetDownloadDir changes where received files are saved (used by phone apps).
func (e *Engine) SetDownloadDir(dir string) {
	if dir == "" {
		return
	}
	s := e.cfg.update(func(s *Settings) { s.DownloadDir = dir })
	e.emit(Event{T: "settings", Data: s})
}
