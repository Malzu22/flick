package engine

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errBadIdentity = errors.New("device identity mismatch")

type statusErr struct {
	Code int
	Msg  string
}

func (s *statusErr) Error() string {
	if s.Msg != "" {
		return s.Msg
	}
	return fmt.Sprintf("HTTP %d", s.Code)
}

func errStatus(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var m struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &m)
	return &statusErr{Code: resp.StatusCode, Msg: m.Error}
}

func statusCode(err error) int {
	var s *statusErr
	if errors.As(err, &s) {
		return s.Code
	}
	return 0
}

// ---------- server ----------

func (e *Engine) startLAN() error {
	port := e.opt.Port
	if e.lanPort != 0 {
		port = e.lanPort
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
		if err != nil {
			return err
		}
	}
	e.lanPort = ln.Addr().(*net.TCPAddr).Port
	mux := http.NewServeMux()
	mux.HandleFunc("/api/hello", e.hHello)
	mux.HandleFunc("/api/offer", e.hOffer)
	mux.HandleFunc("/api/chunk", e.hChunk)
	mux.HandleFunc("/api/finish", e.hFinish)
	mux.HandleFunc("/api/cancel", e.hCancel)
	srv := &http.Server{
		Handler:           mux,
		TLSConfig:         e.serverTLS(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 16,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		ErrorLog:          nil,
	}
	srv.SetKeepAlivesEnabled(true)
	e.lanLn = ln
	e.lanSrv = srv
	go func() {
		if err := srv.ServeTLS(ln, "", ""); err != nil && err != http.ErrServerClosed && e.ctx.Err() == nil {
			e.logf("lan server: %v", err)
		}
	}()
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func callerFP(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return fingerprint(r.TLS.PeerCertificates[0].Raw)
}

func remoteIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (e *Engine) hHello(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method")
		return
	}
	fp := callerFP(r)
	var info DeviceInfo
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&info); err != nil || fp == "" || info.FP != fp || idFromFP(fp) != info.ID {
		writeErr(w, 400, "bad hello")
		return
	}
	if !e.cfg.settings().Discoverable && !e.isTrusted(info.ID) {
		writeErr(w, 404, "not found")
		return
	}
	e.seen(info, remoteIP(r), false)
	writeJSON(w, 200, e.Info())
}

type offerReq struct {
	From  DeviceInfo `json:"from"`
	XID   string     `json:"xid"` // sender's transfer id; the same on retries
	Items []Item     `json:"items"`
	Text  string     `json:"text,omitempty"`
}

type fileStatus struct {
	FID     int      `json:"fid"`
	Missing [][2]int `json:"missing,omitempty"`
	Done    bool     `json:"done,omitempty"`
}

type offerResp struct {
	SID   string       `json:"sid"`
	State string       `json:"state"` // pending | accepted | declined | cancelled | failed | done
	Error string       `json:"error,omitempty"`
	Files []fileStatus `json:"files,omitempty"`
	Chunk int          `json:"chunk"`
}

func (e *Engine) hOffer(w http.ResponseWriter, r *http.Request) {
	fp := callerFP(r)
	if fp == "" {
		writeErr(w, 401, "no identity")
		return
	}
	switch r.Method {
	case http.MethodPost:
		var req offerReq
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&req); err != nil {
			writeErr(w, 400, "bad offer")
			return
		}
		if req.From.FP != fp || idFromFP(fp) != req.From.ID {
			writeErr(w, 403, "identity mismatch")
			return
		}
		e.seen(req.From, remoteIP(r), false)
		resp, code := e.rx.offer(fp, &req)
		writeJSON(w, code, resp)
	case http.MethodGet:
		sid := r.URL.Query().Get("sid")
		wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
		if wait > 30 {
			wait = 30
		}
		resp, code := e.rx.status(r.Context(), fp, sid, time.Duration(wait)*time.Second)
		writeJSON(w, code, resp)
	default:
		writeErr(w, 405, "method")
	}
}

func (e *Engine) hChunk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeErr(w, 405, "method")
		return
	}
	fp := callerFP(r)
	q := r.URL.Query()
	fid, err1 := strconv.Atoi(q.Get("fid"))
	idx, err2 := strconv.Atoi(q.Get("i"))
	crc, err3 := strconv.ParseUint(q.Get("crc"), 16, 32)
	if fp == "" || err1 != nil || err2 != nil || err3 != nil {
		writeErr(w, 400, "bad chunk")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(90 * time.Second))
	code, msg := e.rx.chunk(fp, q.Get("sid"), fid, idx, uint32(crc), r.ContentLength, r.Body)
	if code != 200 {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (e *Engine) hFinish(w http.ResponseWriter, r *http.Request) {
	fp := callerFP(r)
	resp, code := e.rx.finish(fp, r.URL.Query().Get("sid"))
	writeJSON(w, code, resp)
}

func (e *Engine) hCancel(w http.ResponseWriter, r *http.Request) {
	fp := callerFP(r)
	e.rx.cancelBySender(fp, r.URL.Query().Get("sid"))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---------- client ----------

func (e *Engine) newTransport(expectFP string, conns int) *http.Transport {
	d := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 15 * time.Second}
	return &http.Transport{
		Proxy:                 nil, // never send local traffic through a proxy
		DialContext:           d.DialContext,
		TLSClientConfig:       e.clientTLS(expectFP),
		TLSHandshakeTimeout:   8 * time.Second,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   conns,
		MaxConnsPerHost:       conns,
		IdleConnTimeout:       90 * time.Second,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
		WriteBufferSize:       256 << 10,
		ReadBufferSize:        64 << 10,
		ExpectContinueTimeout: 0,
	}
}

func (e *Engine) clientFor(fp string) *http.Client {
	e.trMu.Lock()
	defer e.trMu.Unlock()
	tr := e.transports[fp]
	if tr == nil {
		tr = e.newTransport(fp, e.opt.Workers+4)
		e.transports[fp] = tr
	}
	return &http.Client{Transport: tr}
}

func (e *Engine) helloClient() *http.Client {
	e.trMu.Lock()
	defer e.trMu.Unlock()
	if e.helloTr == nil {
		e.helloTr = e.newTransport("", 2)
		e.helloTr.MaxIdleConns = 8
		e.helloTr.IdleConnTimeout = 20 * time.Second
	}
	return &http.Client{Transport: e.helloTr, Timeout: 5 * time.Second}
}

func (e *Engine) peerCall(ctx context.Context, p *Peer, method, path string, body io.Reader, size int64, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, method, "https://"+p.Addr+path, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.ContentLength = size
		if strings.HasPrefix(path, "/api/chunk") {
			req.Header.Set("Content-Type", "application/octet-stream")
		} else {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	resp, err := e.clientFor(p.FP).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != 202 {
		return errStatus(resp)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return nil
}
