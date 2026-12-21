//go:build darwin && !ios

package engine

import (
	"errors"
	"os/exec"
	"strings"
)

func pickNative(mode string) ([]string, error) {
	var script string
	switch mode {
	case "folder":
		script = `tell me to activate
set f to choose folder with prompt "Choose a folder to send"
return POSIX path of f`
	case "downloaddir":
		script = `tell me to activate
set f to choose folder with prompt "Choose where received files are saved"
return POSIX path of f`
	default:
		script = `tell me to activate
set fs to choose file with prompt "Choose files to send" with multiple selections allowed
set out to ""
repeat with f in fs
set out to out & POSIX path of f & linefeed
end repeat
return out`
	}
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return nil, errors.New("no selection")
	}
	var paths []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			if len(l) > 1 {
				l = strings.TrimSuffix(l, "/")
			}
			paths = append(paths, l)
		}
	}
	return paths, nil
}

func openPath(p string) error   { return exec.Command("open", p).Start() }
func revealPath(p string) error { return exec.Command("open", "-R", p).Start() }
