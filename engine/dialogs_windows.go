//go:build windows

package engine

import (
	"encoding/base64"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

const createNoWindow = 0x08000000

func hiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return c
}

func psEncode(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[i*2] = byte(v)
		b[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

const psHeader = `[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
[System.Windows.Forms.Application]::EnableVisualStyles()
$owner = New-Object System.Windows.Forms.Form -Property @{TopMost=$true; ShowInTaskbar=$false; WindowState='Minimized'}
$owner.Show(); $owner.Hide()
`

func pickNative(mode string) ([]string, error) {
	var script string
	switch mode {
	case "folder", "downloaddir":
		title := "Choose a folder to send"
		if mode == "downloaddir" {
			title = "Choose where received files are saved"
		}
		script = psHeader + `$d = New-Object System.Windows.Forms.FolderBrowserDialog
$d.Description = '` + title + `'
$d.ShowNewFolderButton = $true
try { $d.UseDescriptionForTitle = $true } catch {}
if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Out.Write($d.SelectedPath) }`
	default:
		script = psHeader + `$d = New-Object System.Windows.Forms.OpenFileDialog
$d.Multiselect = $true
$d.Title = 'Choose files to send'
$d.Filter = 'All files (*.*)|*.*'
if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Out.Write(($d.FileNames -join "` + "`n" + `")) }`
	}
	out, err := hiddenCmd("powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-ExecutionPolicy", "Bypass", "-EncodedCommand", psEncode(script)).Output()
	if err != nil {
		return nil, errors.New("couldn't open the file picker")
	}
	var paths []string
	for _, l := range strings.Split(strings.TrimSpace(strings.TrimPrefix(string(out), "\ufeff")), "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			paths = append(paths, l)
		}
	}
	return paths, nil
}

func openPath(p string) error   { return hiddenCmd("explorer.exe", p).Start() }
func revealPath(p string) error { return hiddenCmd("explorer.exe", "/select,", p).Start() }
