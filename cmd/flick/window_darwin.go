//go:build darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func findAppBrowser() string {
	home, _ := os.UserHomeDir()
	for _, app := range []string{
		"Google Chrome.app/Contents/MacOS/Google Chrome",
		"Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"Brave Browser.app/Contents/MacOS/Brave Browser",
		"Chromium.app/Contents/MacOS/Chromium",
	} {
		for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
			if p := filepath.Join(root, app); exists(p) {
				return p
			}
		}
	}
	return ""
}

func browserCmd(bin string, args ...string) *exec.Cmd { return exec.Command(bin, args...) }

func openDefaultBrowser(url string) { _ = exec.Command("open", url).Start() }

func showError(msg string) {
	msg = strings.ReplaceAll(msg, `"`, `'`)
	_ = exec.Command("osascript", "-e", `display alert "Flick" message "`+msg+`" as critical`).Run()
}
