//go:build windows

package wormhole

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"syscall"
)

// createTmpFile makes a temporary file that Windows itself deletes when it is
// closed, even if the program is killed. (Flick: deleting an open file, as the
// other platforms do, fails on Windows and left the zip behind.)
func createTmpFile() (*os.File, error) {
	const (
		fileShareDelete   = 0x4
		attrTemporary     = 0x100
		flagDeleteOnClose = 0x04000000
		accessDelete      = 0x00010000
	)
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	name := filepath.Join(os.TempDir(), "flick-send-"+hex.EncodeToString(b)+".tmp")
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE|accessDelete,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|fileShareDelete,
		nil, syscall.CREATE_NEW, attrTemporary|flagDeleteOnClose, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}
