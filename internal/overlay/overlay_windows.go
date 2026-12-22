//go:build windows

package overlay

import (
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	shcore                  = syscall.NewLazyDLL("shcore.dll")
	procFindWindowExW       = user32.NewProc("FindWindowExW")
	procGetWindowThreadPID  = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procIsIconic            = user32.NewProc("IsIconic")
	procGetWindow           = user32.NewProc("GetWindow")
	procGetWindowLongPtrW   = user32.NewProc("GetWindowLongPtrW")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procShowWindow          = user32.NewProc("ShowWindow")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procMonitorFromPoint    = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
	procGetDpiForMonitor    = shcore.NewProc("GetDpiForMonitor")
)

const (
	swHide            = 0
	swShowNoActivate  = 4
	swShowMinNoActive = 7
	swpNoSize         = 0x0001
	swpNoMove         = 0x0002
	swpNoActivate     = 0x0010
	swpShowWindow     = 0x0040
	gwHwndPrev        = 3
	gwlExStyle        = -20
	wsExTopmost       = 0x0008
	monitorNearest    = 2
)

var (
	hwndTopmost   = ^uintptr(0) // HWND_TOPMOST (-1)
	hwndNoTopmost = ^uintptr(1) // HWND_NOTOPMOST (-2)
)

type rect struct{ Left, Top, Right, Bottom int32 }

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

var (
	mu        sync.Mutex
	active    bool
	saved     rect
	visible   bool
	iconic    bool
	topmost   bool
	above     uintptr // the visible window just above ours
	prevFocus uintptr
)

// mainWindow finds this process's Wails window.
func mainWindow() uintptr {
	class, _ := syscall.UTF16PtrFromString("wailsWindow")
	pid := uint32(os.Getpid())
	var h uintptr
	for {
		h, _, _ = procFindWindowExW.Call(0, h, uintptr(unsafe.Pointer(class)), 0)
		if h == 0 {
			return 0
		}
		var owner uint32
		procGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&owner)))
		if owner == pid {
			return h
		}
	}
}

func isTopmost(h uintptr) bool {
	ex, _, _ := procGetWindowLongPtrW.Call(h, uintptr(int32ToUintptr(gwlExStyle)))
	return ex&wsExTopmost != 0
}

func int32ToUintptr(v int32) uintptr { return uintptr(v) }

func visibleAbove(h uintptr) uintptr {
	for p := h; ; {
		p, _, _ = procGetWindow.Call(p, gwHwndPrev)
		if p == 0 {
			return 0
		}
		if v, _, _ := procIsWindowVisible.Call(p); v != 0 {
			return p
		}
	}
}

func enter(r Request) bool {
	mu.Lock()
	defer mu.Unlock()
	h := mainWindow()
	if h == 0 {
		return false
	}
	if !active {
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&saved)))
		v, _, _ := procIsWindowVisible.Call(h)
		i, _, _ := procIsIconic.Call(h)
		visible, iconic, topmost = v != 0, i != 0, isTopmost(h)
		above = visibleAbove(h)
		// Remember who had focus, to give it back if the overlay ends up
		// with it (when asked to, or after a click on Undo).
		prevFocus = 0
		if f, _, _ := procGetForegroundWindow.Call(); f != h {
			prevFocus = f
		}
		active = true
	}

	var pt struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32, monitorNearest)
	mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
	dpi := uint32(96)
	if procGetDpiForMonitor.Find() == nil {
		var dx, dy uint32
		if r, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); r == 0 && dx > 0 {
			dpi = dx
		}
	}
	scale := func(v int) int32 { return int32(v * int(dpi) / 96) }
	w, hh, gap := scale(r.Width), scale(r.Height), scale(14)
	x, y := pt.X-w/2, pt.Y-hh-gap // above the pointer
	if y < mi.Work.Top {
		y = pt.Y + gap + scale(8) // below, clear of the cursor
	}
	x = clamp(x, mi.Work.Left+4, mi.Work.Right-w-4)
	y = clamp(y, mi.Work.Top+4, mi.Work.Bottom-hh-4)

	if i, _, _ := procIsIconic.Call(h); i != 0 {
		procShowWindow.Call(h, swShowNoActivate)
	}
	place := func() {
		procSetWindowPos.Call(h, hwndTopmost, uintptr(x), uintptr(y), uintptr(w), uintptr(hh), swpNoActivate|swpShowWindow)
	}
	place()
	// Moving to a monitor with another scale makes the window resize itself
	// to keep its logical size; set the size again once that has happened.
	time.AfterFunc(40*time.Millisecond, place)

	if r.Focus {
		procSetForegroundWindow.Call(h)
	}
	return true
}

func clamp(v, lo, hi int32) int32 {
	if hi < lo {
		return lo
	}
	return max(lo, min(v, hi))
}

func exit() {
	mu.Lock()
	defer mu.Unlock()
	h := mainWindow()
	if h == 0 || !active {
		return
	}
	active = false
	if !visible {
		procShowWindow.Call(h, swHide)
	}
	procSetWindowPos.Call(h, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	after := hwndNoTopmost
	if topmost {
		after = hwndTopmost
	} else if above != 0 && !isTopmost(above) {
		after = above // slide back under the window that was above us
	}
	procSetWindowPos.Call(h, after, uintptr(saved.Left), uintptr(saved.Top),
		uintptr(saved.Right-saved.Left), uintptr(saved.Bottom-saved.Top), swpNoActivate)
	if visible && iconic {
		procShowWindow.Call(h, swShowMinNoActive)
	}
	if f, _, _ := procGetForegroundWindow.Call(); prevFocus != 0 && f == h {
		procSetForegroundWindow.Call(prevFocus)
	}
	prevFocus = 0
}

func installReopen() {}
