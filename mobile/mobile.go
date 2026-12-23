// Package mobile is the API the Android and iPhone apps use (via gomobile).
package mobile

import (
	"context"
	"net"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/Malzu22/flick/engine"
	"github.com/Malzu22/flick/web"
)

// Platform is implemented by the native app. Any method may be a no-op.
type Platform interface {
	// OpenFD opens a content:// document for reading and returns a file
	// descriptor the engine will close, or -1.
	OpenFD(uri string) int64
	// FileReceived is called for every file that arrives (media scan etc).
	FileReceived(path string)
	// ShowNotice shows a system notification.
	ShowNotice(title, body string)
	// Addresses lists the phone's network addresses, "ip/prefix" per line.
	Addresses() string
}

type hooks struct{ p Platform }

func (h hooks) OpenFD(uri string) int64 {
	if h.p == nil {
		return -1
	}
	return h.p.OpenFD(uri)
}
func (h hooks) FileReceived(path string) {
	if h.p != nil {
		h.p.FileReceived(path)
	}
}
func (h hooks) Notify(title, body string) {
	if h.p != nil {
		h.p.ShowNotice(title, body)
	}
}

var (
	mu  sync.Mutex
	eng *engine.Engine
	url string
)

// Start runs Flick and returns the interface address, or "error: ..." on failure.
// Calling it again returns the running instance's address.
func Start(dataDir, downloadDir, cacheDir, name, model, platform string, p Platform) string {
	mu.Lock()
	defer mu.Unlock()
	if eng != nil {
		return url
	}
	if cacheDir != "" {
		_ = os.MkdirAll(cacheDir, 0o700)
		_ = os.Setenv("TMPDIR", cacheDir)
	}
	if runtime.GOOS == "android" {
		useFallbackDNS()
	}
	engine.UIFiles = web.FS()
	opt := engine.Options{
		DataDir:     dataDir,
		DownloadDir: downloadDir,
		DeviceName:  name,
		Platform:    platform,
		Model:       model,
		Workers:     4,
		NoUDP:       platform == "ios",
	}
	if p != nil {
		opt.Hooks = hooks{p: p}
		opt.Addresses = p.Addresses
	}
	e, err := engine.New(opt)
	if err != nil {
		return "error: " + err.Error()
	}
	if err := e.Start(); err != nil {
		return "error: " + err.Error()
	}
	eng = e
	url = e.UIURL()
	return url
}

// Resume re-opens network sockets after the app returns to the foreground.
func Resume() {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e != nil {
		e.RestartNetwork()
	}
}

// Stop shuts Flick down.
func Stop() {
	mu.Lock()
	defer mu.Unlock()
	if eng != nil {
		eng.Stop()
		eng = nil
		url = ""
	}
}

// SetDownloadDir changes where received files are saved.
func SetDownloadDir(dir string) {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e != nil {
		e.SetDownloadDir(dir)
	}
}

// ActiveTransfers reports how many transfers are running.
func ActiveTransfers() int64 {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e == nil {
		return 0
	}
	return int64(e.ActiveTransfers())
}

// Version returns the app version.
func Version() string { return engine.AppVersion }

// Android has no /etc/resolv.conf for Go's resolver; ask public DNS directly.
func useFallbackDNS() {
	servers := []string{"8.8.8.8:53", "1.1.1.1:53", "9.9.9.9:53"}
	var n int
	var nmu sync.Mutex
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			nmu.Lock()
			s := servers[n%len(servers)]
			n++
			nmu.Unlock()
			d := net.Dialer{Timeout: 4 * time.Second}
			return d.DialContext(ctx, "udp", s)
		},
	}
}
