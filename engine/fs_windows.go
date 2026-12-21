//go:build windows

package engine

import (
	"syscall"
	"unsafe"
)

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeEx = kernel32.NewProc("GetDiskFreeSpaceExW")
	procSetFileAttrs  = kernel32.NewProc("SetFileAttributesW")
)

func diskFree(path string) (int64, error) {
	p, err := syscall.UTF16PtrFromString(nearestDir(path))
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	r, _, e := procGetDiskFreeEx.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)))
	if r == 0 {
		return 0, e
	}
	return int64(avail), nil
}

func hidePath(path string) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	const hidden = 0x2
	procSetFileAttrs.Call(uintptr(unsafe.Pointer(p)), hidden)
}
