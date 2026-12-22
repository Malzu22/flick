package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// window shows the interface in an app-style browser window
// (Edge/Chrome "app" mode) or, failing that, the default browser.
type window struct {
	url     string
	profile string
	mu      sync.Mutex
	cmd     *exec.Cmd
	alive   bool
	app     bool // opened as our own app window at least once
}

func newWindow(url, dataDir string) *window {
	return &window{url: url, profile: filepath.Join(dataDir, "window")}
}

func (w *window) open() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if bin := findAppBrowser(); bin != "" {
		args := []string{
			"--app=" + w.url,
			"--user-data-dir=" + w.profile,
			"--no-first-run", "--no-default-browser-check", "--disable-sync",
			"--disable-background-mode", "--disable-extensions", "--disable-default-apps",
			// keep the window's profile small and quiet; it may be on a USB drive
			"--disable-component-update", "--disable-background-networking", "--disk-cache-size=1048576",
			"--disable-features=Translate,msEdgeSidebarV2,msImplicitSignin",
			"--window-size=1180,820",
		}
		cmd := browserCmd(bin, args...)
		if err := cmd.Start(); err == nil {
			log.Printf("window: %s", filepath.Base(bin))
			w.app = true
			if !w.alive {
				w.cmd = cmd
				w.alive = true
				go func(c *exec.Cmd) {
					_ = c.Wait()
					w.mu.Lock()
					if w.cmd == c {
						w.alive = false
					}
					w.mu.Unlock()
				}(cmd)
			} else {
				go func() { _ = cmd.Wait() }()
			}
			return
		}
	}
	openDefaultBrowser(w.url)
}

// closed reports whether our app window was opened and its process has ended.
func (w *window) closed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.app && !w.alive
}

func (w *window) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.alive && w.cmd != nil && w.cmd.Process != nil {
		_ = w.cmd.Process.Kill()
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
