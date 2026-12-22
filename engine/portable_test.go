package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func cfgAt(app, pc, std, name string) *config {
	data := filepath.Join(app, "Flick Data")
	_ = os.MkdirAll(data, 0o755)
	return loadConfig(&Options{SettingsDir: data, PortableRoot: app, PCKey: pc, DeviceName: name, DownloadDir: std}, std)
}

func rawDownload(t *testing.T, app string) string {
	var f configFile
	if err := readJSONFile(filepath.Join(app, "Flick Data", "settings.json"), &f); err != nil {
		t.Fatal(err)
	}
	return f.Settings.DownloadDir
}

func TestPortableDownloadFolder(t *testing.T) {
	tmp := t.TempDir()
	e, f := filepath.Join(tmp, "E"), filepath.Join(tmp, "F") // the same stick under two drive letters
	std1, std2 := filepath.Join(tmp, "pc1", "Downloads", "Flick"), filepath.Join(tmp, "pc2", "Downloads", "Flick")

	// The default follows the PC and is never saved as a fixed path.
	c := cfgAt(e, "pc1", std1, "PC one")
	if c.settings().DownloadDir != std1 || rawDownload(t, e) != "" {
		t.Fatalf("default: %q saved %q", c.settings().DownloadDir, rawDownload(t, e))
	}
	if c = cfgAt(e, "pc2", std2, "PC two"); c.settings().DownloadDir != std2 {
		t.Fatalf("second PC: %q", c.settings().DownloadDir)
	}

	// A folder on the stick is relative and survives a new drive letter.
	c.update(func(s *Settings) { s.DownloadDir = filepath.Join(e, "Received", "all") })
	if got := rawDownload(t, e); got != "./Received/all" {
		t.Fatalf("saved %q", got)
	}
	if err := os.Rename(e, f); err != nil {
		t.Fatal(err)
	}
	c = cfgAt(f, "pc1", std1, "PC one")
	if got, want := c.settings().DownloadDir, filepath.Join(f, "Received", "all"); got != want {
		t.Fatalf("after move %q, want %q", got, want)
	}

	// A folder that only exists on one PC: others use their default without
	// forgetting the choice.
	only1 := filepath.Join(tmp, "disk-of-pc1", "Big")
	_ = os.MkdirAll(only1, 0o755)
	c.update(func(s *Settings) { s.DownloadDir = only1 })
	if err := os.Rename(filepath.Dir(only1), filepath.Dir(only1)+"-gone"); err != nil {
		t.Fatal(err)
	}
	c = cfgAt(f, "pc2", std2, "PC two")
	c.update(func(s *Settings) { s.Theme = "dark" })
	if c.settings().DownloadDir != std2 || rawDownload(t, f) != only1 {
		t.Fatalf("elsewhere: %q saved %q", c.settings().DownloadDir, rawDownload(t, f))
	}
	// Choosing something new does replace it.
	c.update(func(s *Settings) { s.DownloadDir = filepath.Join(f, "In") })
	c.update(func(s *Settings) { s.DownloadDir = std2 })
	if got := rawDownload(t, f); got != "" {
		t.Fatalf("new choice saved as %q", got)
	}
}

func TestPortableNames(t *testing.T) {
	app := filepath.Join(t.TempDir(), "app")
	c := cfgAt(app, "pc1", "/d", "First PC")
	c.update(func(s *Settings) { s.Name = "Office"; s.Theme = "dark"; s.AutoAcceptTrusted = false })
	c = cfgAt(app, "pc2", "/d", "Second PC")
	if s := c.settings(); s.Name != "Second PC" || s.Theme != "dark" || s.AutoAcceptTrusted {
		t.Fatalf("second PC: %+v", s)
	}
	if s := cfgAt(app, "pc1", "/d", "First PC").settings(); s.Name != "Office" {
		t.Fatalf("first PC renamed to %q", s.Name)
	}
}

func TestSettingsFromOldVersion(t *testing.T) {
	app := filepath.Join(t.TempDir(), "app")
	data := filepath.Join(app, "Flick Data")
	_ = os.MkdirAll(data, 0o755)
	std := filepath.Join(app, "..", "Downloads", "Flick")
	std = filepath.Clean(std)
	_ = writeJSONFile(filepath.Join(data, "settings.json"), map[string]interface{}{
		"settings": Settings{Name: "Mo's PC", DownloadDir: std, Theme: "light"}, "known": map[string]*KnownPeer{"x": {Trusted: true}}})
	c := cfgAt(app, "pc1", std, "Default")
	if s := c.settings(); s.Name != "Mo's PC" || s.DownloadDir != std || !c.known()["x"].Trusted || rawDownload(t, app) != "" {
		t.Fatalf("%+v saved %q", s, rawDownload(t, app))
	}
}
