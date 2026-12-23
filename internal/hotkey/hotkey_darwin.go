//go:build darwin

package hotkey

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Carbon -framework Cocoa

// Defined in hotkey_darwin.m: this file uses //export, so its preamble may
// hold declarations only.
void *gtwRegister(int id, int keyCode, int *status);
void gtwUnregister(void *ref);
*/
import "C"

import (
	"fmt"
	"sync"
	"unsafe"
)

// macKeyCodes maps letters to US-layout virtual key codes (kVK_ANSI_*).
var macKeyCodes = map[Key]int{
	'A': 0x00, 'S': 0x01, 'D': 0x02, 'F': 0x03, 'H': 0x04, 'G': 0x05, 'Z': 0x06, 'X': 0x07,
	'C': 0x08, 'V': 0x09, 'B': 0x0B, 'Q': 0x0C, 'W': 0x0D, 'E': 0x0E, 'R': 0x0F, 'Y': 0x10,
	'T': 0x11, 'O': 0x1F, 'U': 0x20, 'I': 0x22, 'P': 0x23, 'L': 0x25, 'J': 0x26, 'K': 0x28,
	'N': 0x2D, 'M': 0x2E,
}

var (
	mu       sync.Mutex
	nextID   = 1
	handlers = map[int]func(){}
)

//export gtwHotkeyPressed
func gtwHotkeyPressed(id C.int) {
	mu.Lock()
	f := handlers[int(id)]
	mu.Unlock()
	if f != nil {
		go f() // never block the main thread
	}
}

func register(key Key, notify func()) (func(), error) {
	mu.Lock()
	id := nextID
	nextID++
	handlers[id] = notify
	mu.Unlock()

	var status C.int
	ref := C.gtwRegister(C.int(id), C.int(macKeyCodes[key]), &status)
	if ref == nil {
		mu.Lock()
		delete(handlers, id)
		mu.Unlock()
		if status == -9878 { // eventHotKeyExistsErr
			return nil, ErrTaken
		}
		return nil, fmt.Errorf("hotkey: RegisterEventHotKey failed (%d)", int(status))
	}
	return func() {
		C.gtwUnregister(unsafe.Pointer(ref))
		mu.Lock()
		delete(handlers, id)
		mu.Unlock()
	}, nil
}
