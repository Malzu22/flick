//go:build !windows && !darwin

package main

import (
	"log"
	"os/exec"
)

func findAppBrowser() string {
	for _, b := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"} {
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

func browserCmd(bin string, args ...string) *exec.Cmd { return exec.Command(bin, args...) }

func openDefaultBrowser(url string) { _ = exec.Command("xdg-open", url).Start() }

func showError(msg string) { log.Print(msg) }
