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
