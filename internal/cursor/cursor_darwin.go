//go:build darwin

package cursor

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>

static int gtw_cursor(double *x, double *y) {
	CGEventRef e = CGEventCreate(NULL);
	if (e == NULL) return 0;
	CGPoint p = CGEventGetLocation(e);
	CFRelease(e);
	*x = p.x;
	*y = p.y;
	return 1;
}
*/
import "C"

func position() (int, int, bool) {
	var x, y C.double
	if C.gtw_cursor(&x, &y) == 0 {
		return 0, 0, false
	}
	return int(x), int(y), true
}
