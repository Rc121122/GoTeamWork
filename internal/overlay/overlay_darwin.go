//go:build darwin

package overlay

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework CoreGraphics

int gtwOverlayEnter(int width, int height, int focus);
void gtwOverlayExit(void);
void gtwInstallReopen(void);
*/
import "C"

func enter(r Request) bool {
	focus := 0
	if r.Focus {
		focus = 1
	}
	return C.gtwOverlayEnter(C.int(r.Width), C.int(r.Height), C.int(focus)) == 1
}

func exit() { C.gtwOverlayExit() }

func installReopen() { C.gtwInstallReopen() }
