// Package hotkey registers one system-wide keyboard shortcut and reports
// when it is pressed, even while another app has focus.
//
// Each platform uses the system's own hotkey service, which needs no special
// permission: RegisterEventHotKey on macOS (unlike a keyboard event tap, it
// does not need Accessibility or Input Monitoring), RegisterHotKey on
// Windows and XGrabKey on Linux with X11. Wayland has no global shortcuts
// for ordinary apps; Register returns ErrUnsupported there.
package hotkey

import "errors"

// ErrUnsupported means this platform or session cannot register global
// shortcuts.
var ErrUnsupported = errors.New("global shortcuts are not available here")

// ErrTaken means another app already owns the shortcut.
var ErrTaken = errors.New("another app already uses this shortcut")

// Key is the letter of the shortcut, 'A' to 'Z'.
type Key byte

// Hotkey is a registered shortcut. Pressed receives a value each time the
// user presses it; it is closed by Unregister.
type Hotkey struct {
	Pressed <-chan struct{}
	stop    func()
}

// Unregister releases the shortcut.
func (h *Hotkey) Unregister() {
	if h != nil && h.stop != nil {
		h.stop()
		h.stop = nil
	}
}

// Register claims Control+Shift+key (on every platform, including macOS,
// where Control is the ⌃ key and not ⌘).
func Register(key Key) (*Hotkey, error) {
	if key < 'A' || key > 'Z' {
		return nil, errors.New("hotkey: only letters are supported")
	}
	pressed := make(chan struct{}, 1)
	notify := func() {
		select {
		case pressed <- struct{}{}:
		default: // one pending press is enough
		}
	}
	stop, err := register(key, notify)
	if err != nil {
		return nil, err
	}
	return &Hotkey{Pressed: pressed, stop: func() { stop(); close(pressed) }}, nil
}
