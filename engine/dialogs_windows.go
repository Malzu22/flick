//go:build windows

package engine

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// Files and folders are chosen with Windows' own picker (IFileOpenDialog) and
// opened through the shell. No helper programs or scripts are started.

var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")

	user32                  = syscall.NewLazyDLL("user32.dll")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procGetClassName        = user32.NewProc("GetClassNameW")

	shell32          = syscall.NewLazyDLL("shell32.dll")
	procShellExecute = shell32.NewProc("ShellExecuteW")

	clsidFileOpenDialog = syscall.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = syscall.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}

	pickMu sync.Mutex
)

// comObj is any COM interface; methods are called by their place in the table.
type comObj struct{ vtbl *[32]uintptr }

const (
	comRelease = 2
	// IFileOpenDialog
	dlgShow       = 3
	dlgSetOptions = 9
	dlgGetOptions = 10
	dlgSetTitle   = 17
	dlgGetResults = 27
	// IShellItemArray
	arrGetCount  = 7
	arrGetItemAt = 8
	// IShellItem
	itemGetDisplayName = 5

	fosPickFolders     = 0x20
	fosForceFileSystem = 0x40
	fosAllowMulti      = 0x200
	fosPathMustExist   = 0x800
	fosFileMustExist   = 0x1000
	sigdnFileSysPath   = 0x80058000
	hrCancelled        = 0x800704C7
)

func (o *comObj) call(method int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return uint32(r)
}

func failed(hr uint32) bool { return int32(hr) < 0 }

func pickNative(mode string) ([]string, error) {
	if !pickMu.TryLock() {
		return nil, errors.New("a file picker is already open")
	}
	defer pickMu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const apartment, noDDE = 0x2, 0x4
	if hr, _, _ := procCoInitializeEx.Call(0, apartment|noDDE); !failed(uint32(hr)) {
		defer procCoUninitialize.Call()
	}
	var dlg *comObj
	const inProc = 1
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, inProc,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dlg)))
	if failed(uint32(hr)) || dlg == nil {
		return nil, fmt.Errorf("couldn't open the file picker (%08x)", uint32(hr))
	}
	defer dlg.call(comRelease)

	title := "Choose files to send"
	var opts uint32
	dlg.call(dlgGetOptions, uintptr(unsafe.Pointer(&opts)))
	opts |= fosForceFileSystem | fosPathMustExist
	switch mode {
	case "folder":
		title = "Choose folders to send"
		opts |= fosPickFolders | fosAllowMulti
	case "downloaddir":
		title = "Choose where received files are saved"
		opts |= fosPickFolders
	default:
		opts |= fosAllowMulti | fosFileMustExist
	}
	dlg.call(dlgSetOptions, uintptr(opts))
	t, _ := syscall.UTF16PtrFromString(title)
	dlg.call(dlgSetTitle, uintptr(unsafe.Pointer(t)))

	switch hr := dlg.call(dlgShow, flickWindow()); {
	case hr == hrCancelled:
		return nil, nil
	case failed(hr):
		return nil, fmt.Errorf("the file picker failed (%08x)", hr)
	}
	var arr *comObj
	if hr := dlg.call(dlgGetResults, uintptr(unsafe.Pointer(&arr))); failed(hr) || arr == nil {
		return nil, fmt.Errorf("the file picker failed (%08x)", hr)
	}
	defer arr.call(comRelease)
	var n uint32
	arr.call(arrGetCount, uintptr(unsafe.Pointer(&n)))
	paths := make([]string, 0, n)
	for i := uint32(0); i < n; i++ {
		var it *comObj
		if failed(arr.call(arrGetItemAt, uintptr(i), uintptr(unsafe.Pointer(&it)))) || it == nil {
			continue
		}
		var name *uint16
		if !failed(it.call(itemGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name)))) && name != nil {
			paths = append(paths, wideString(name))
			procCoTaskMemFree.Call(uintptr(unsafe.Pointer(name)))
		}
		it.call(comRelease)
	}
	return paths, nil
}

func wideString(p *uint16) string {
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

// flickWindow is the window the picker belongs to: ours, which the person just
// clicked in, so the picker opens on top of it.
func flickWindow() uintptr {
	h, _, _ := procGetForegroundWindow.Call()
	if h == 0 {
		return 0
	}
	var buf [64]uint16
	procGetClassName.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if syscall.UTF16ToString(buf[:]) != "Chrome_WidgetWin_1" {
		return 0
	}
	return h
}

// ShellOpen opens a file, folder or address with its usual program.
func ShellOpen(target string) error { return shellRun(target, "") }

func shellRun(file, args string) error {
	op, _ := syscall.UTF16PtrFromString("open")
	f, err := syscall.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	var a uintptr
	var ap *uint16
	if args != "" {
		if ap, err = syscall.UTF16PtrFromString(args); err != nil {
			return err
		}
		a = uintptr(unsafe.Pointer(ap))
	}
	const showNormal = 1
	r, _, _ := procShellExecute.Call(0, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(f)), a, 0, showNormal)
	runtime.KeepAlive(ap)
	if r <= 32 {
		return errors.New("Windows has no program that opens this")
	}
	return nil
}

func openPath(p string) error   { return ShellOpen(p) }
func revealPath(p string) error { return shellRun("explorer.exe", `/select,"`+p+`"`) }
