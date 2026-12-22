//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// machineID returns the ID Windows gave this installation.
func machineID() string {
	const wow64_64 = 0x0100
	key, _ := syscall.UTF16PtrFromString(`SOFTWARE\Microsoft\Cryptography`)
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, key, 0, syscall.KEY_READ|wow64_64, &h) != nil {
		return ""
	}
	defer syscall.RegCloseKey(h)
	name, _ := syscall.UTF16PtrFromString("MachineGuid")
	var buf [128]uint16
	n := uint32(len(buf) * 2)
	var typ uint32
	if syscall.RegQueryValueEx(h, name, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf[:n/2])
}

// storeDataDir returns the app's own data folder when Flick was installed as a
// Windows package (Microsoft Store), or "". Windows removes it on uninstall.
func storeDataDir() string {
	var buf [256]uint16
	n := uint32(len(buf))
	get := syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentPackageFamilyName")
	if get.Find() != nil {
		return ""
	}
	if r, _, _ := get.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return "" // not a package
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages", syscall.UTF16ToString(buf[:]), "LocalState", "Flick")
}
