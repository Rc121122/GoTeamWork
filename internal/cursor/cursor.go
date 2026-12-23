// Package cursor reads the mouse position, so the share HUD can appear next
// to the pointer.
//
// It replaces github.com/go-vgo/robotgo, which the app used for this one call
// but which pulled in screenshot, OCR and input-automation libraries and their
// system dependencies. Each platform needs only a few lines here.
package cursor

// Position returns the pointer position in screen coordinates (origin at the
// top-left of the main display). ok is false when it cannot be determined,
// for example on Linux without an X11 display.
func Position() (x, y int, ok bool) { return position() }
