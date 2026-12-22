package engine

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Settings are user-editable options.
type Settings struct {
	Name              string `json:"name"`
	DownloadDir       string `json:"downloadDir"`
	AutoAcceptTrusted bool   `json:"autoAcceptTrusted"`
	KeepRunning       bool   `json:"keepRunning"`
	Discoverable      bool   `json:"discoverable"`
	RendezvousURL     string `json:"rendezvousUrl,omitempty"`
	TransitRelay      string `json:"transitRelay,omitempty"`
	Theme             string `json:"theme"` // auto | light | dark
}

// KnownPeer is remembered between runs.
type KnownPeer struct {
	DeviceInfo
	Addr    string `json:"addr"`
	Trusted bool   `json:"trusted"`
	Manual  bool   `json:"manual"`
	Recent  bool   `json:"recent"`
	Seen    int64  `json:"seen"`
}

type configFile struct {
	Settings Settings              `json:"settings"`
	Names    map[string]string     `json:"names,omitempty"` // portable: device name on each PC
	Known    map[string]*KnownPeer `json:"known"`
}

type config struct {
	mu   sync.Mutex
	path string
	data configFile

	// portable use
	root        string // the program's folder
	pc          string
	stdDownload string // this PC's Downloads/Flick
	elsewhere   string // saved download folder that doesn't exist on this PC
}

func loadConfig(opt *Options, stdDownload string) *config {
	c := &config{path: filepath.Join(opt.SettingsDir, "settings.json"), root: opt.PortableRoot, pc: opt.PCKey, stdDownload: stdDownload}
	_ = readJSONFile(c.path, &c.data)
	s := &c.data.Settings
	fresh := s.Name == ""
	if c.pc != "" {
		if c.data.Names == nil {
			c.data.Names = map[string]string{}
			if !fresh { // settings from a version that wasn't portable
				c.data.Names[c.pc] = s.Name
			}
		}
		s.Name = c.data.Names[c.pc]
	}
	if s.Name == "" {
		s.Name = opt.DeviceName
	}
	switch {
	case s.DownloadDir == "" && (fresh || c.root == ""):
		s.DownloadDir = opt.DownloadDir
	case c.root != "":
		s.DownloadDir = c.resolveDownload(s.DownloadDir)
	}
	if fresh {
		s.AutoAcceptTrusted = true
		s.Discoverable = true
	}
	if s.Theme == "" {
		s.Theme = "auto"
	}
	if c.data.Known == nil {
		c.data.Known = map[string]*KnownPeer{}
	}
	_ = c.saveLocked()
	return c
}

// resolveDownload turns a saved download folder into one for this PC.
func (c *config) resolveDownload(saved string) string {
	if saved == "" || saved == c.stdDownload {
		return c.stdDownload
	}
	if saved == "." || strings.HasPrefix(saved, "./") {
		return filepath.Join(c.root, filepath.FromSlash(saved))
	}
	if isDir(saved) || isDir(filepath.Dir(saved)) {
		return saved
	}
	c.elsewhere = saved
	return c.stdDownload
}

// savedDownload is the reverse: this PC's default is saved as "", and folders
// next to the program as relative paths, because drive letters change.
func (c *config) savedDownload(dir string) string {
	if dir == c.stdDownload {
		return c.elsewhere
	}
	if rel, err := filepath.Rel(c.root, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		if rel == "." {
			return "."
		}
		return "./" + filepath.ToSlash(rel)
	}
	return dir
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (c *config) saveLocked() error {
	out := c.data
	if c.root != "" {
		out.Settings.DownloadDir = c.savedDownload(out.Settings.DownloadDir)
	}
	if c.pc != "" {
		c.data.Names[c.pc] = c.data.Settings.Name
	}
	return writeJSONSafe(c.path, &out)
}

func (c *config) settings() Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data.Settings
}

func (c *config) update(fn func(s *Settings)) Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	before := c.data.Settings.DownloadDir
	fn(&c.data.Settings)
	if c.data.Settings.DownloadDir != before {
		c.elsewhere = "" // a new choice replaces the one from another PC
	}
	_ = c.saveLocked()
	return c.data.Settings
}

func (c *config) known() map[string]*KnownPeer {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]*KnownPeer, len(c.data.Known))
	for k, v := range c.data.Known {
		cp := *v
		out[k] = &cp
	}
	return out
}

func (c *config) remember(p *Peer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := c.data.Known[p.ID]
	if k == nil {
		if !p.Trusted && !p.Manual && !p.Recent {
			return // only remember devices the user has used
		}
		k = &KnownPeer{}
		c.data.Known[p.ID] = k
	}
	k.DeviceInfo = p.DeviceInfo
	k.Addr = p.Addr
	k.Trusted = p.Trusted
	k.Manual = k.Manual || p.Manual
	k.Recent = k.Recent || p.Recent
	k.Seen = p.LastSeen.UnixMilli()
	_ = c.saveLocked()
}

func (c *config) setTrusted(p *Peer, trusted bool) {
	c.mu.Lock()
	k := c.data.Known[p.ID]
	if k == nil {
		k = &KnownPeer{}
		c.data.Known[p.ID] = k
	}
	k.DeviceInfo = p.DeviceInfo
	k.Addr = p.Addr
	k.Trusted = trusted
	k.Manual = p.Manual
	k.Seen = p.LastSeen.UnixMilli()
	if !trusted && !k.Manual && !k.Recent {
		delete(c.data.Known, p.ID)
	}
	_ = c.saveLocked()
	c.mu.Unlock()
}

func (c *config) forget(id string) {
	c.mu.Lock()
	delete(c.data.Known, id)
	_ = c.saveLocked()
	c.mu.Unlock()
}
