//go:build linux && cgo

package clipboard

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

// gtwHasTarget asks the clipboard owner which formats it offers (TARGETS)
// and reports 1 if one of them is named name, 0 if not, -1 if it could not
// tell (no display, no owner, or no answer within a short time).
static int gtwHasTarget(const char *name) {
	Display *d = XOpenDisplay(NULL);
	if (d == NULL) return -1;
	int result = -1;
	Atom clip = XInternAtom(d, "CLIPBOARD", False);
	Atom targets = XInternAtom(d, "TARGETS", False);
	Atom prop = XInternAtom(d, "GTW_TARGETS", False);
	Window w = XCreateSimpleWindow(d, DefaultRootWindow(d), 0, 0, 1, 1, 0, 0, 0);
	if (XGetSelectionOwner(d, clip) == None) goto out;
	XConvertSelection(d, clip, targets, prop, w, CurrentTime);
	XFlush(d);
	for (int i = 0; i < 60; i++) { // up to about 300 ms
		XEvent ev;
		if (XCheckTypedWindowEvent(d, w, SelectionNotify, &ev)) {
			if (ev.xselection.property == None) goto out;
			Atom type; int format; unsigned long n, rest; unsigned char *data = NULL;
			if (XGetWindowProperty(d, w, prop, 0, 1024, False, XA_ATOM, &type, &format, &n, &rest, &data) == Success && data != NULL) {
				result = 0;
				Atom *atoms = (Atom *)data;
				for (unsigned long j = 0; j < n; j++) {
					char *an = XGetAtomName(d, atoms[j]);
					if (an != NULL) {
						if (strcmp(an, name) == 0) result = 1;
						XFree(an);
					}
				}
				XFree(data);
			}
			goto out;
		}
		struct timespec ts = { 0, 5000000 };
		nanosleep(&ts, NULL);
	}
out:
	XDestroyWindow(d, w);
	XCloseDisplay(d);
	return result;
}
*/
import "C"

import "unsafe"

// concealed checks for x-kde-passwordManagerHint, which KeePassXC and other
// password managers offer alongside a copied secret on X11.
func concealed() (bool, bool) {
	name := C.CString("x-kde-passwordManagerHint")
	defer C.free(unsafe.Pointer(name))
	switch C.gtwHasTarget(name) {
	case 1:
		return true, true
	case 0:
		return false, true
	}
	return false, false
}
