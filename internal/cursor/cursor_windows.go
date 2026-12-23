//go:build windows

package cursor

import (
	"syscall"
	"unsafe"
)

var getCursorPos = syscall.NewLazyDLL("user32.dll").NewProc("GetCursorPos")

func position() (int, int, bool) {
	var pt struct{ X, Y int32 }
	if r, _, _ := getCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return 0, 0, false
	}
	return int(pt.X), int(pt.Y), true
}
