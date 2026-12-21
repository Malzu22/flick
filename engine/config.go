package engine

import (
	"path/filepath"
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
	Known    map[string]*KnownPeer `json:"known"`
}

type config struct {
	mu   sync.Mutex
	path string
	data configFile
}

func loadConfig(dataDir string, defName, defDownload string) *config {
	c := &config{path: filepath.Join(dataDir, "settings.json")}
	_ = readJSONFile(c.path, &c.data)
	s := &c.data.Settings
	fresh := s.Name == ""
	if s.Name == "" {
		s.Name = defName
	}
	if s.DownloadDir == "" {
		s.DownloadDir = defDownload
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

func (c *config) saveLocked() error { return writeJSONFile(c.path, &c.data) }

func (c *config) settings() Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data.Settings
}

func (c *config) update(fn func(s *Settings)) Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(&c.data.Settings)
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
