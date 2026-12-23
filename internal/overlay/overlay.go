// Package overlay turns the app's one window into a small floating overlay
// next to the pointer, and back.
//
// Wails v2 has a single window, so the clipboard gopher borrows it: Enter
// saves the window's frame and stacking, shrinks it, floats it above other
// apps (also over full-screen apps on macOS) and shows it without taking
// keyboard focus unless asked to; Exit puts everything back, including the
// app that had focus before. Copying in another app therefore never moves
// focus away from it, so the next paste still lands where the user expects.
//
// macOS and Windows do this natively. Elsewhere Enter returns false and the
// caller falls back to the portable Wails window calls.
package overlay

// Request describes the overlay to show.
type Request struct {
	Width, Height int  // size in logical pixels
	Focus         bool // take keyboard focus (for a picker); restored by Exit
}

// Enter shows the window as an overlay, above or below the pointer depending
// on the room on screen. Calling it again while active moves and resizes it.
// It returns false when this platform has no native support.
func Enter(r Request) bool { return enter(r) }

// Exit restores the window and the focused app. It does nothing when the
// overlay is not shown.
func Exit() { exit() }

// KeepReachable makes sure the window can be brought back after it is
// closed while the app keeps running: on macOS, clicking the Dock icon
// shows it again. Call it once the app has started.
func KeepReachable() { installReopen() }
