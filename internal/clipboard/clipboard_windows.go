//go:build windows

package clipboard

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"

	xclip "golang.design/x/clipboard"
)

// Plain syscalls instead of cgo, so Windows builds need no C compiler, and
// the wide-character API so file names in any language survive.
var (
	user32           = syscall.NewLazyDLL("user32.dll")
	shell32          = syscall.NewLazyDLL("shell32.dll")
	openClipboard    = user32.NewProc("OpenClipboard")
	closeClipboard   = user32.NewProc("CloseClipboard")
	getClipboardData = user32.NewProc("GetClipboardData")
	dragQueryFileW   = shell32.NewProc("DragQueryFileW")

	kernel32                   = syscall.NewLazyDLL("kernel32.dll")
	registerClipboardFormatW   = user32.NewProc("RegisterClipboardFormatW")
	isClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	emptyClipboard             = user32.NewProc("EmptyClipboard")
	setClipboardData           = user32.NewProc("SetClipboardData")
	globalAlloc                = kernel32.NewProc("GlobalAlloc")
	globalFree                 = kernel32.NewProc("GlobalFree")
	globalLock                 = kernel32.NewProc("GlobalLock")
	globalUnlock               = kernel32.NewProc("GlobalUnlock")
	getClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
)

const cfHDROP = 15

// filesOnClipboard returns the paths copied in Explorer, if any.
func filesOnClipboard() []string {
	// The clipboard is owned per thread while it is open.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if r, _, _ := openClipboard.Call(0); r == 0 {
		return nil
	}
	defer closeClipboard.Call()

	h, _, _ := getClipboardData.Call(cfHDROP)
	if h == 0 {
		return nil
	}
	n, _, _ := dragQueryFileW.Call(h, 0xFFFFFFFF, 0, 0)
	paths := make([]string, 0, n)
	for i := uintptr(0); i < n; i++ {
		size, _, _ := dragQueryFileW.Call(h, i, 0, 0)
		if size == 0 {
			continue
		}
		buf := make([]uint16, size+1)
		dragQueryFileW.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), size+1)
		paths = append(paths, syscall.UTF16ToString(buf))
	}
	return paths
}

// ReadClipboard returns what is on the clipboard: files first, then an
// image, then text.
func ReadClipboard() (*ClipboardItem, error) {
	if err := xclip.Init(); err != nil {
		return nil, err
	}
	if files := filesOnClipboard(); len(files) > 0 {
		return &ClipboardItem{Type: ClipboardFile, Files: files}, nil
	}
	if img := xclip.Read(xclip.FmtImage); len(img) > 0 {
		return &ClipboardItem{Type: ClipboardImage, Image: img}, nil
	}
	if text := xclip.Read(xclip.FmtText); len(text) > 0 {
		return &ClipboardItem{Type: ClipboardText, Text: string(text)}, nil
	}
	return nil, errors.New("no supported clipboard content found")
}

func clipFormat(name string) uintptr {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	f, _, _ := registerClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	return f
}

// concealed reports whether the app that copied asked clipboard tools to
// leave the item alone. Password managers such as KeePass, Bitwarden and
// 1Password set these formats; Windows' own clipboard history honours them.
// See "Cloud Clipboard and Clipboard History Formats" in Microsoft's
// clipboard documentation.
func concealed() (bool, bool) {
	for _, name := range []string{"ExcludeClipboardContentFromMonitorProcessing", "Clipboard Viewer Ignore"} {
		if f := clipFormat(name); f != 0 {
			if r, _, _ := isClipboardFormatAvailable.Call(f); r != 0 {
				return true, true
			}
		}
	}
	// These two carry a DWORD; 0 means "keep this out of history and sync".
	for _, name := range []string{"CanIncludeInClipboardHistory", "CanUploadToCloudClipboard"} {
		f := clipFormat(name)
		if f == 0 {
			continue
		}
		if r, _, _ := isClipboardFormatAvailable.Call(f); r == 0 {
			continue
		}
		if dwordFormat(f) == 0 {
			return true, true
		}
	}
	return false, true
}

func dwordFormat(f uintptr) uint32 {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := openClipboard.Call(0); r == 0 {
		return 1
	}
	defer closeClipboard.Call()
	h, _, _ := getClipboardData.Call(f)
	if h == 0 {
		return 1
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return 1
	}
	defer globalUnlock.Call(h)
	return *(*uint32)(memAt(p))
}

// writeFiles puts the paths on the clipboard as CF_HDROP, the format
// Explorer's Copy uses, so Paste inserts the files themselves.
func writeFiles(paths []string) error {
	var names []uint16
	for _, p := range paths {
		u, err := syscall.UTF16FromString(p) // includes the NUL
		if err != nil {
			return err
		}
		names = append(names, u...)
	}
	names = append(names, 0) // the list ends with an empty name
	const header = 20        // sizeof(DROPFILES)
	size := header + len(names)*2

	const gmemMoveable, gmemZeroInit = 0x0002, 0x0040
	h, _, _ := globalAlloc.Call(gmemMoveable|gmemZeroInit, uintptr(size))
	if h == 0 {
		return errors.New("out of memory")
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		globalFree.Call(h)
		return errors.New("out of memory")
	}
	buf := unsafe.Slice((*byte)(memAt(p)), size)
	buf[0] = header // DROPFILES.pFiles: offset of the names
	buf[16] = 1     // DROPFILES.fWide: names are UTF-16
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[header])), len(names)), names)
	globalUnlock.Call(h)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := openClipboard.Call(0); r == 0 {
		globalFree.Call(h)
		return errors.New("the clipboard is busy")
	}
	defer closeClipboard.Call()
	emptyClipboard.Call()
	if r, _, _ := setClipboardData.Call(cfHDROP, h); r == 0 {
		globalFree.Call(h)
		return errors.New("could not put the files on the clipboard")
	}
	return nil // the system owns h now
}

// memAt turns an address returned by GlobalLock into a pointer.
func memAt(p uintptr) unsafe.Pointer { return unsafe.Add(unsafe.Pointer(nil), p) }

func changeCount() (uint64, bool) {
	n, _, _ := getClipboardSequenceNumber.Call()
	return uint64(n), true
}
