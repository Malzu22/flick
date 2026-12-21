//go:build linux && !android

package engine

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
)

func pickNative(mode string) ([]string, error) {
	args := []string{"--file-selection", "--separator=\n"}
	switch mode {
	case "folder", "downloaddir":
		args = append(args, "--directory")
	default:
		args = append(args, "--multiple")
	}
	out, err := exec.Command("zenity", args...).Output()
	if err != nil {
		return nil, errors.New("file picker not available")
	}
	var paths []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			paths = append(paths, l)
		}
	}
	return paths, nil
}

func openPath(p string) error   { return exec.Command("xdg-open", p).Start() }
func revealPath(p string) error { return exec.Command("xdg-open", filepath.Dir(p)).Start() }
