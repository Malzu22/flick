package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPCKey(t *testing.T) {
	a := pcKey("DESKTOP-1", "guid-a")
	if a != pcKey("DESKTOP-1", "guid-a") {
		t.Error("not stable")
	}
	if a == pcKey("DESKTOP-1", "guid-b") || a == pcKey("DESKTOP-2", "guid-a") {
		t.Error("different computers share a key")
	}
	if k := pcKey("مكتب", "x"); filepath.Base(k) != k || k[:3] != "PC-" {
		t.Errorf("bad key %q", k)
	}
}

func TestPortablePaths(t *testing.T) {
	app := t.TempDir()
	p, fresh, ok := portablePaths(app, "PC1-abc")
	if !ok || !fresh {
		t.Fatalf("ok=%v fresh=%v", ok, fresh)
	}
	if p.settings != filepath.Join(app, "Flick Data") || p.dir != filepath.Join(app, "Flick Data", "PCs", "PC1-abc") {
		t.Errorf("paths %+v", p)
	}
	_ = os.WriteFile(filepath.Join(p.settings, "settings.json"), []byte("{}"), 0o600)
	if _, fresh, _ := portablePaths(app, "PC2-def"); fresh {
		t.Error("second PC should reuse the settings")
	}
	// A place that can't be written to (here: a file where the folder should be).
	blocked := filepath.Join(app, "file")
	_ = os.WriteFile(blocked, nil, 0o600)
	if _, _, ok := portablePaths(blocked, "PC1"); ok {
		t.Error("expected not ok")
	}
}

func TestImportOld(t *testing.T) {
	old, app := t.TempDir(), t.TempDir()
	for _, n := range []string{"settings.json", "device-cert.pem", "device-key.pem", "history.json"} {
		_ = os.WriteFile(filepath.Join(old, n), []byte(n), 0o600)
	}
	p, _, _ := portablePaths(app, "PC1")
	importOld(old, p)
	for n, d := range map[string]string{"settings.json": p.settings, "device-cert.pem": p.dir, "device-key.pem": p.dir, "history.json": p.dir} {
		if b, _ := os.ReadFile(filepath.Join(d, n)); string(b) != n {
			t.Errorf("%s not imported", n)
		}
		if !exists(filepath.Join(old, n)) {
			t.Errorf("%s removed from the old folder", n)
		}
	}
}
