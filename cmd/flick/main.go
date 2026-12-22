// Command flick is the desktop app (Windows, Mac, Linux).
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Malzu22/flick/engine"
	"github.com/Malzu22/flick/web"
)

type instance struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

var (
	quitOnce sync.Once
	quitCh   = make(chan struct{})
)

func quit() { quitOnce.Do(func() { close(quitCh) }) }

func main() {
	dataFlag := flag.String("data", "", "settings folder")
	portable := flag.Bool("portable", runtime.GOOS == "windows", "keep settings in \"Flick Data\" next to the program")
	port := flag.Int("port", 0, "network port (default 48555)")
	uiPort := flag.Int("ui-port", 0, "local interface port")
	shell := flag.Bool("shell", false, "run inside a native app window (prints the interface address)")
	noWindow := flag.Bool("no-window", false, "don't open a window")
	name := flag.String("name", "", "device name (first run)")
	download := flag.String("download", "", "download folder (first run)")
	workers := flag.Int("workers", 6, "parallel connections per transfer")
	flag.Parse()

	paths := findData(*dataFlag, *portable)
	_ = os.MkdirAll(paths.dir, 0o700)
	setupLog(paths.dir, *shell)

	instPath := filepath.Join(paths.dir, "instance.json")
	if !*shell && tellInstance(instPath, "show") {
		return
	}

	engine.UIFiles = web.FS()
	var win *window
	opt := engine.Options{
		DataDir:      paths.dir,
		SettingsDir:  paths.settings,
		PortableRoot: paths.root,
		PCKey:        paths.pc,
		Installed:    storeDataDir() != "",
		DownloadDir:  *download,
		DeviceName:   firstNonEmpty(*name, defaultName()),
		Platform:     platformName(),
		Model:        modelName(),
		Port:         *port,
		UIPort:       *uiPort,
		Workers:      *workers,
		Desktop:      true,
		OnQuit:       quit,
	}
	opt.OnShow = func() {
		if *shell {
			fmt.Println("FLICK_SHOW")
			return
		}
		if win != nil {
			win.open()
		}
	}
	e, err := engine.New(opt)
	if err != nil {
		fatal(err)
	}
	if err := e.Start(); err != nil {
		fatal(err)
	}
	url := e.UIURL()
	tok := url[strings.Index(url, "?t=")+3:]
	b, _ := json.Marshal(instance{URL: strings.Split(url, "?")[0], Token: tok, PID: os.Getpid()})
	_ = os.WriteFile(instPath, b, 0o600)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; quit() }()

	if *shell {
		fmt.Println("FLICK_URL=" + url)
		go func() {
			_, _ = io.Copy(io.Discard, bufio.NewReader(os.Stdin)) // parent app closed
			quit()
		}()
	} else {
		win = newWindow(url, paths.dir)
		if !*noWindow {
			win.open()
		}
		go watchdog(e, win, *noWindow)
	}

	<-quitCh
	e.Stop()
	if win != nil {
		win.close()
	}
	if cur, err := os.ReadFile(instPath); err == nil && strings.Contains(string(cur), fmt.Sprintf(`"pid":%d`, os.Getpid())) {
		os.Remove(instPath)
	}
}

// watchdog quits once the window is gone and nothing is happening,
// unless the user asked Flick to keep running in the background.
func watchdog(e *engine.Engine, win *window, headless bool) {
	start := time.Now()
	idle := 0
	for {
		time.Sleep(2 * time.Second)
		n, last := e.UIClients()
		// When our own window's process has ended there's nothing to wait
		// for: stop soon, so a USB drive can be unplugged.
		grace := 25 * time.Second
		if win.closed() {
			grace = 3 * time.Second
		}
		if headless || e.KeepRunning() || (last.IsZero() && time.Since(start) < 45*time.Second) {
			idle = 0
			continue
		}
		if n > 0 || time.Since(last) < grace || e.ActiveTransfers() > 0 {
			idle = 0
			continue
		}
		idle++
		if idle < 2 { // confirm twice, so a reload or waking from sleep doesn't count
			continue
		}
		log.Printf("window closed; quitting")
		quit()
		return
	}
}

// tellInstance sends "show" or "quit" to the Flick described by instPath and
// reports whether one is running.
func tellInstance(instPath, cmd string) bool {
	b, err := os.ReadFile(instPath)
	if err != nil {
		return false
	}
	var in instance
	if json.Unmarshal(b, &in) != nil || in.URL == "" {
		return false
	}
	c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	req, err := http.NewRequest("POST", in.URL+"ui/"+cmd, nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-Flick-Token", in.Token)
	req.Host = strings.TrimSuffix(strings.TrimPrefix(in.URL, "http://"), "/")
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func setupLog(dataDir string, shell bool) {
	p := filepath.Join(dataDir, "flick.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 5<<20 {
		_ = os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	if shell || runtime.GOOS == "windows" {
		log.SetOutput(f)
	} else {
		log.SetOutput(io.MultiWriter(os.Stderr, f))
	}
}

func fatal(err error) {
	log.Printf("fatal: %v", err)
	showError("Flick couldn't start: " + err.Error())
	os.Exit(1)
}

func defaultDataDir() string {
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("APPDATA"); d != "" {
			return filepath.Join(d, "Flick")
		}
	case "darwin":
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, "Library", "Application Support", "Flick")
		}
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "flick")
	}
	return ".flick"
}

func platformName() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	default:
		return runtime.GOOS
	}
}

func modelName() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows PC"
	case "darwin":
		return "Mac"
	}
	return "Linux"
}

func defaultName() string {
	first := ""
	if u, err := user.Current(); err == nil {
		n := u.Name
		if n == "" {
			n = u.Username
		}
		if i := strings.LastIndex(n, `\`); i >= 0 {
			n = n[i+1:]
		}
		if f := strings.Fields(n); len(f) > 0 {
			first = f[0]
		}
	}
	if first != "" && first != "root" {
		first = strings.ToUpper(first[:1]) + first[1:]
		switch runtime.GOOS {
		case "windows":
			return first + "'s PC"
		case "darwin":
			return first + "'s Mac"
		}
		return first + "'s computer"
	}
	h, _ := os.Hostname()
	h = strings.TrimSuffix(h, ".local")
	return strings.ReplaceAll(h, "-", " ")
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
