package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Portable mode (the default on Windows): everything Flick writes for itself
// lives in "Flick Data" next to the program, so the folder can be moved, copied
// or run from a USB drive, and nothing is left in the PC's user profile.
//
//	Flick.exe
//	Flick Data/
//	  settings.json          shared by every PC: options and trusted devices
//	  PCs/<name>-<hash>/     this PC only: identity, history, window, log
//
// The identity is per PC on purpose. If a copied folder kept one identity, two
// PCs running it at the same time would take each other for themselves.
const dataFolderName = "Flick Data"

type dataPaths struct {
	dir      string // this computer's files
	settings string // folder of the shared settings
	root     string // folder the program is in; empty when not portable
	pc       string
}

func normalPaths(dir string) dataPaths { return dataPaths{dir: dir, settings: dir} }

// portablePaths prepares "Flick Data" in appDir. ok is false when the folder
// can't be written to (a write-protected drive, Program Files).
func portablePaths(appDir, pc string) (p dataPaths, fresh, ok bool) {
	data := filepath.Join(appDir, dataFolderName)
	p = dataPaths{dir: filepath.Join(data, "PCs", pc), settings: data, root: appDir, pc: pc}
	fresh = !exists(filepath.Join(data, "settings.json"))
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return p, fresh, false
	}
	probe := filepath.Join(p.dir, ".write-test")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		return p, fresh, false
	}
	_ = os.Remove(probe)
	return p, fresh, true
}

// pcKey names a computer: readable, and different for cloned machines.
func pcKey(host, machine string) string {
	var b strings.Builder
	for _, r := range host {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	name := b.String()
	if name == "" {
		name = "PC"
	}
	if len(name) > 40 {
		name = name[:40]
	}
	h := sha256.Sum256([]byte(machine + "|" + strings.ToLower(host)))
	return name + "-" + hex.EncodeToString(h[:3])
}

// importOld copies the settings of a non-portable Flick (1.0 kept them in
// AppData) into a new portable folder, so names and trusted devices carry over.
// The old folder is left alone.
func importOld(old string, p dataPaths) {
	if !exists(filepath.Join(old, "settings.json")) {
		return
	}
	// Two copies with one identity can't run side by side; close the old one.
	inst := filepath.Join(old, "instance.json")
	if tellInstance(inst, "quit") {
		for i := 0; i < 50 && exists(inst); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	for name, dir := range map[string]string{
		"settings.json":   p.settings,
		"device-cert.pem": p.dir,
		"device-key.pem":  p.dir,
		"history.json":    p.dir,
	} {
		b, err := os.ReadFile(filepath.Join(old, name))
		if err != nil {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			log.Printf("import %s: %v", name, err)
		}
	}
}

// findData decides where Flick keeps its files.
func findData(flagDir string, portable bool) dataPaths {
	if flagDir != "" {
		if a, err := filepath.Abs(flagDir); err == nil {
			flagDir = a
		}
		return normalPaths(flagDir)
	}
	if dir := storeDataDir(); dir != "" {
		return normalPaths(dir)
	}
	if !portable {
		return normalPaths(defaultDataDir())
	}
	exe, err := os.Executable()
	if err != nil {
		return normalPaths(defaultDataDir())
	}
	host, _ := os.Hostname()
	p, fresh, ok := portablePaths(filepath.Dir(exe), pcKey(host, machineID()))
	if !ok {
		return normalPaths(defaultDataDir())
	}
	if fresh {
		importOld(defaultDataDir(), p)
	}
	// Don't keep the drive busy as anyone's working folder, or Windows
	// refuses to eject it while a program Flick opened is still running.
	if home, err := os.UserHomeDir(); err == nil {
		_ = os.Chdir(home)
	}
	return p
}
