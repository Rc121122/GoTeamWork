//go:build windows

package hotkey

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procPostThreadMsg    = user32.NewProc("PostThreadMessageW")
	procGetThreadID      = kernel32.NewProc("GetCurrentThreadId")
)

const (
	modControl                 = 0x0002
	modShift                   = 0x0004
	modNoRepeat                = 0x4000
	wmHotkey                   = 0x0312
	wmQuit                     = 0x0012
	errHotkeyAlreadyRegistered = 1409
)

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
	private uint32
}

// register runs RegisterHotKey and a message loop on one locked OS thread:
// WM_HOTKEY is posted to the thread that registered the key.
func register(key Key, notify func()) (func(), error) {
	type result struct {
		tid uintptr
		err error
	}
	started := make(chan result, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		tid, _, _ := procGetThreadID.Call()
		const id = 1
		r, _, e := procRegisterHotKey.Call(0, id, modControl|modShift|modNoRepeat, uintptr(key))
		if r == 0 {
			if errno, ok := e.(syscall.Errno); ok && errno == errHotkeyAlreadyRegistered {
				started <- result{err: ErrTaken}
			} else {
				started <- result{err: fmt.Errorf("hotkey: RegisterHotKey failed: %v", e)}
			}
			return
		}
		defer procUnregisterHotKey.Call(0, id)
		started <- result{tid: tid}
		var m msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 { // WM_QUIT or error
				return
			}
			if m.message == wmHotkey {
				notify()
			}
		}
	}()
	res := <-started
	if res.err != nil {
		return nil, res.err
	}
	return func() {
		procPostThreadMsg.Call(res.tid, wmQuit, 0, 0)
		<-done
	}, nil
}
