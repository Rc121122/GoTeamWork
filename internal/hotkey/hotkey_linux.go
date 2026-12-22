//go:build linux && cgo

package hotkey

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/keysym.h>
#include <stdlib.h>

static int gtwErr = 0;
static int gtwOnError(Display *d, XErrorEvent *e) { gtwErr = e->error_code; return 0; }

// gtwGrab claims Control+Shift+key on the root window, also with Caps Lock
// and Num Lock on, since X11 matches modifiers exactly. It returns 0 on
// success, 1 when the key is already grabbed by another client, -1 when
// there is no X display.
static int gtwGrab(Display *d, int keysym) {
	unsigned int extra[] = { 0, LockMask, Mod2Mask, LockMask | Mod2Mask };
	KeyCode code = XKeysymToKeycode(d, (KeySym)keysym);
	Window root = DefaultRootWindow(d);
	XErrorHandler old = XSetErrorHandler(gtwOnError);
	gtwErr = 0;
	for (int i = 0; i < 4; i++) {
		XGrabKey(d, code, ControlMask | ShiftMask | extra[i], root, False, GrabModeAsync, GrabModeAsync);
	}
	XSync(d, False);
	XSetErrorHandler(old);
	if (gtwErr != 0) {
		for (int i = 0; i < 4; i++) XUngrabKey(d, code, ControlMask | ShiftMask | extra[i], root);
		XSync(d, False);
		return 1;
	}
	return 0;
}

// gtwNext reports 1 for each press of the grabbed key and 0 when no event
// is waiting.
static int gtwNext(Display *d) {
	while (XPending(d) > 0) {
		XEvent ev;
		XNextEvent(d, &ev);
		if (ev.type == KeyPress) return 1;
	}
	return 0;
}
*/
import "C"

import (
	"os"
	"time"
)

func register(key Key, notify func()) (func(), error) {
	if os.Getenv("DISPLAY") == "" {
		return nil, ErrUnsupported // Wayland without XWayland, or no display
	}
	d := C.XOpenDisplay(nil)
	if d == nil {
		return nil, ErrUnsupported
	}
	// XK_a..XK_z are the lowercase letters' code points.
	switch C.gtwGrab(d, C.int(key-'A'+'a')) {
	case 1:
		C.XCloseDisplay(d)
		return nil, ErrTaken
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer C.XCloseDisplay(d)
		t := time.NewTicker(40 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				for C.gtwNext(d) == 1 {
					notify()
				}
			}
		}
	}()
	return func() { close(stop); <-done }, nil
}
