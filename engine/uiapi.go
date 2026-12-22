package engine

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// UIFiles holds the interface assets (set by the app before Start).
var UIFiles fs.FS

func (e *Engine) startUI() error { return e.startUIOn(e.opt.UIPort) }

func (e *Engine) startUIOn(port int) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(e.opt.UIAddr, strconv.Itoa(port)))
	if err != nil && port != 0 {
		ln, err = net.Listen("tcp", net.JoinHostPort(e.opt.UIAddr, "0"))
	}
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ui/", e.uiAPI)
	mux.HandleFunc("/", e.uiStatic)
	srv := &http.Server{Handler: e.uiGuard(mux), ReadHeaderTimeout: 10 * time.Second}
	e.uiLn = ln
	e.uiSrv = srv
	go func() { _ = srv.Serve(ln) }()
	return nil
}

// uiGuard blocks other websites and other users from using the interface.
func (e *Engine) uiGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != e.opt.UIAddr {
			http.Error(w, "forbidden", 403)
			return
		}
		if t := r.URL.Query().Get("t"); t != "" && r.URL.Path == "/" {
			if t == e.uiToken {
				http.SetCookie(w, &http.Cookie{Name: "flick_t", Value: e.uiToken, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusFound)
				return
			}
			http.Error(w, "This link has expired. Open Flick again.", 403)
			return
		}
		if !e.uiAuthed(r) {
			if strings.HasPrefix(r.URL.Path, "/ui/") {
				writeErr(w, 401, "unauthorized")
				return
			}
			if r.URL.Path == "/" || r.URL.Path == "/index.html" {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `<!doctype html><meta charset=utf-8><title>Flick</title><body style="font-family:system-ui;padding:40px">This window has expired. Close it and open Flick again.</body>`)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (e *Engine) uiAuthed(r *http.Request) bool {
	if c, err := r.Cookie("flick_t"); err == nil && c.Value == e.uiToken {
		return true
	}
	return r.Header.Get("X-Flick-Token") == e.uiToken
}

func (e *Engine) uiStatic(w http.ResponseWriter, r *http.Request) {
	if UIFiles == nil {
		http.Error(w, "no interface", 500)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	b, err := fs.ReadFile(UIFiles, p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch filepath.Ext(p) {
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case ".js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	case ".json", ".webmanifest":
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'")
	_, _ = w.Write(b)
}

type uiState struct {
	Me        DeviceInfo  `json:"me"`
	Settings  Settings    `json:"settings"`
	Peers     []*Peer     `json:"peers"`
	Transfers []*Transfer `json:"transfers"`
	Requests  []*Request  `json:"requests"`
	Desktop   bool        `json:"desktop"`
	Platform  string      `json:"platform"`
	IPs       []string    `json:"ips"`
	Port      int         `json:"port"`
	Version   string      `json:"version"`
	Scanning  bool        `json:"scanning"`
	Portable  bool        `json:"portable"`
	DataPath  string      `json:"dataPath"`
	Installed bool        `json:"installed"`
}

func (e *Engine) state() *uiState {
	st := &uiState{
		Me: e.Info(), Settings: e.cfg.settings(), Peers: e.peerList(), Transfers: e.transferList(),
		Desktop: e.opt.Desktop, Platform: e.opt.Platform, Port: e.lanPort, Version: AppVersion,
		Portable: e.opt.PortableRoot != "", DataPath: e.opt.SettingsDir, Installed: e.opt.Installed,
	}
	e.mu.Lock()
	for _, r := range e.requests {
		st.Requests = append(st.Requests, r)
	}
	e.mu.Unlock()
	for _, n := range localIPv4s() {
		st.IPs = append(st.IPs, n.IP.String())
	}
	e.scanMu.Lock()
	st.Scanning = e.scanning
	e.scanMu.Unlock()
	return st
}

func readBody(r *http.Request, v interface{}) error {
	return json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(v)
}

func (e *Engine) uiAPI(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/ui/")
	if r.Method == http.MethodGet {
		switch p {
		case "state":
			writeJSON(w, 200, e.state())
		case "events":
			e.uiEvents(w, r)
		case "ping":
			writeJSON(w, 200, map[string]string{"ok": "flick"})
		default:
			writeErr(w, 404, "not found")
		}
		return
	}
	if p == "blob/data" {
		if err := e.blobs.deliver(r.URL.Query().Get("req"), r.Body); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	var in struct {
		ID       string                 `json:"id"`
		Targets  []string               `json:"targets"`
		Sources  []SourceRef            `json:"sources"`
		Text     string                 `json:"text"`
		Code     string                 `json:"code"`
		Trust    bool                   `json:"trust"`
		Trusted  bool                   `json:"trusted"`
		Mode     string                 `json:"mode"`
		Address  string                 `json:"address"`
		Path     string                 `json:"path"`
		Files    []blobFile             `json:"files"`
		Settings map[string]interface{} `json:"settings"`
	}
	if r.ContentLength != 0 {
		if err := readBody(r, &in); err != nil && err != io.EOF {
			writeErr(w, 400, "bad request")
			return
		}
	}
	ok := func(v interface{}) {
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		writeJSON(w, 200, v)
	}
	fail := func(err error) { writeErr(w, 400, err.Error()) }
	switch p {
	case "send":
		ids, err := e.Send(in.Targets, in.Sources, in.Text)
		if err != nil {
			fail(err)
			return
		}
		ok(map[string]interface{}{"ids": ids})
	case "code/send":
		id, err := e.SendCode(in.Sources, in.Text)
		if err != nil {
			fail(err)
			return
		}
		ok(map[string]string{"id": id})
	case "code/receive":
		id, err := e.ReceiveCode(in.Code)
		if err != nil {
			fail(err)
			return
		}
		ok(map[string]string{"id": id})
	case "blob/register":
		ok(map[string]interface{}{"sources": e.blobs.register(in.Files)})
	case "pick":
		if !e.opt.Desktop {
			fail(errors.New("not available"))
			return
		}
		paths, err := pickNative(in.Mode)
		if err != nil {
			fail(err)
			return
		}
		ok(map[string]interface{}{"sources": e.describePaths(paths, in.Mode == "folder")})
	case "request/accept":
		if err := e.AcceptRequest(in.ID, in.Trust); err != nil {
			fail(err)
			return
		}
		ok(nil)
	case "request/decline":
		e.DeclineRequest(in.ID)
		ok(nil)
	case "transfer/pause", "transfer/resume", "transfer/cancel":
		t := e.getTransfer(in.ID)
		if t == nil {
			fail(errors.New("not found"))
			return
		}
		t.mu.Lock()
		c := t.ctrl
		t.mu.Unlock()
		if c == nil {
			fail(errors.New("not running"))
			return
		}
		switch p {
		case "transfer/pause":
			c.pause()
		case "transfer/resume":
			c.resume()
		default:
			c.cancel()
		}
		ok(nil)
	case "transfer/retry":
		if err := e.Retry(in.ID); err != nil {
			fail(err)
			return
		}
		ok(nil)
	case "transfer/remove":
		e.removeTransfer(in.ID)
		ok(nil)
	case "history/clear":
		e.clearHistory()
		ok(nil)
	case "settings":
		s := e.applySettings(in.Settings)
		e.emit(Event{T: "settings", Data: s})
		e.emit(Event{T: "me", Data: e.Info()})
		go e.Announce()
		ok(s)
	case "settings/download-dir":
		if !e.opt.Desktop {
			fail(errors.New("not available"))
			return
		}
		paths, err := pickNative("downloaddir")
		if err != nil || len(paths) == 0 {
			fail(errors.New("no folder chosen"))
			return
		}
		s := e.cfg.update(func(s *Settings) { s.DownloadDir = paths[0] })
		e.emit(Event{T: "settings", Data: s})
		ok(s)
	case "peer/add":
		info, err := e.AddByAddress(strings.TrimSpace(in.Address))
		if err != nil {
			fail(errors.New("No Flick device answered at that address"))
			return
		}
		ok(info)
	case "peer/trust":
		e.SetTrusted(in.ID, in.Trusted)
		ok(nil)
	case "peer/forget":
		e.Forget(in.ID)
		ok(nil)
	case "scan":
		go func() { e.Announce(); e.helloKnown(); e.Scan() }()
		ok(nil)
	case "open", "reveal":
		if !e.opt.Desktop {
			fail(errors.New("not available"))
			return
		}
		if in.Path == "" {
			in.Path = e.cfg.settings().DownloadDir
		}
		if !e.pathAllowed(in.Path) {
			fail(errors.New("not allowed"))
			return
		}
		if in.Path == e.cfg.settings().DownloadDir {
			_ = os.MkdirAll(in.Path, 0o755) // nothing received yet
		}
		if _, err := os.Stat(in.Path); err != nil {
			fail(errors.New("That isn't on this computer anymore. It may have been moved, deleted, or received on another PC."))
			return
		}
		var err error
		if p == "open" {
			err = openPath(in.Path)
		} else {
			err = revealPath(in.Path)
		}
		if err != nil {
			fail(err)
			return
		}
		ok(nil)
	case "show":
		if e.opt.OnShow != nil {
			go e.opt.OnShow()
		}
		ok(nil)
	case "quit":
		ok(nil)
		if e.opt.OnQuit != nil {
			go func() { time.Sleep(200 * time.Millisecond); e.opt.OnQuit() }()
		}
	default:
		writeErr(w, 404, "not found")
	}
}

// pathAllowed limits open/reveal to things Flick received or the download folder.
func (e *Engine) pathAllowed(p string) bool {
	p = filepath.Clean(p)
	dl := filepath.Clean(e.cfg.settings().DownloadDir)
	if p == dl || strings.HasPrefix(p, dl+string(os.PathSeparator)) {
		return true
	}
	for _, t := range e.transferList() {
		if t.SavedTo != "" && (p == filepath.Clean(t.SavedTo) || strings.HasPrefix(p, filepath.Clean(t.SavedTo)+string(os.PathSeparator))) {
			return true
		}
		for _, f := range t.Files {
			if f.Path != "" && filepath.Clean(f.Path) == p {
				return true
			}
		}
	}
	return false
}

func (e *Engine) describePaths(paths []string, folder bool) []SourceRef {
	var out []SourceRef
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		ref := SourceRef{Kind: "path", Ref: p, Name: filepath.Base(p), Dir: st.IsDir(), MTime: st.ModTime().UnixMilli()}
		if st.IsDir() {
			var n int64
			var size int64
			_ = filepath.WalkDir(p, func(q string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					if info, err := d.Info(); err == nil {
						size += info.Size()
						n++
					}
				}
				if n > 200000 {
					return filepath.SkipAll
				}
				return nil
			})
			ref.Size = size
		} else {
			ref.Size = st.Size()
		}
		out = append(out, ref)
	}
	return out
}

func (e *Engine) applySettings(m map[string]interface{}) Settings {
	return e.cfg.update(func(s *Settings) {
		for k, v := range m {
			switch k {
			case "name":
				if str, ok := v.(string); ok {
					str = strings.TrimSpace(str)
					if str != "" && len([]rune(str)) <= 40 {
						s.Name = str
					}
				}
			case "autoAcceptTrusted":
				if b, ok := v.(bool); ok {
					s.AutoAcceptTrusted = b
				}
			case "keepRunning":
				if b, ok := v.(bool); ok {
					s.KeepRunning = b
				}
			case "discoverable":
				if b, ok := v.(bool); ok {
					s.Discoverable = b
				}
			case "theme":
				if str, ok := v.(string); ok && (str == "auto" || str == "light" || str == "dark") {
					s.Theme = str
				}
			case "downloadDir":
				if str, ok := v.(string); ok && str != "" && !e.opt.Desktop {
					s.DownloadDir = str
				}
			case "rendezvousUrl":
				if str, ok := v.(string); ok {
					s.RendezvousURL = strings.TrimSpace(str)
				}
			case "transitRelay":
				if str, ok := v.(string); ok {
					s.TransitRelay = strings.TrimSpace(str)
				}
			}
		}
	})
}

func (e *Engine) uiEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "no streaming")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := e.subscribe()
	defer e.unsubscribe(ch)
	_, _ = io.WriteString(w, "retry: 1500\n\n")
	b, _ := json.Marshal(Event{T: "state", Data: e.state()})
	_, _ = w.Write([]byte("data: "))
	_, _ = w.Write(b)
	_, _ = io.WriteString(w, "\n\n")
	fl.Flush()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-e.ctx.Done():
			return
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		case msg := <-ch:
			_, _ = w.Write([]byte("data: "))
			_, _ = w.Write(msg)
			if _, err := io.WriteString(w, "\n\n"); err != nil {
				return
			}
			// drain quickly to batch
			for i := 0; i < 64; i++ {
				select {
				case m := <-ch:
					_, _ = w.Write([]byte("data: "))
					_, _ = w.Write(m)
					_, _ = io.WriteString(w, "\n\n")
					continue
				default:
				}
				break
			}
			fl.Flush()
		}
	}
}
