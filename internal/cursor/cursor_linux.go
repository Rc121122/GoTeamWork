//go:build linux && cgo

package cursor

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <stdlib.h>

static int gtw_cursor(int *x, int *y) {
	Display *d = XOpenDisplay(NULL);
	if (d == NULL) return 0;
	Window root, child;
	int wx, wy;
	unsigned int mask;
	int ok = XQueryPointer(d, DefaultRootWindow(d), &root, &child, x, y, &wx, &wy, &mask);
	XCloseDisplay(d);
	return ok;
}
*/
import "C"

func position() (int, int, bool) {
	var x, y C.int
	if C.gtw_cursor(&x, &y) == 0 {
		return 0, 0, false
	}
	return int(x), int(y), true
}
