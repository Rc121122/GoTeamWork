package hotkey

import (
	"errors"
	"testing"
)

func TestRegisterRejectsNonLetters(t *testing.T) {
	if _, err := Register('1'); err == nil {
		t.Fatal("expected an error for a digit")
	}
}

func TestRegisterWithoutDisplay(t *testing.T) {
	// CI machines have no display: Register must fail cleanly, not crash.
	h, err := Register('V')
	if err != nil {
		if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTaken) {
			t.Logf("register: %v", err)
		}
		return
	}
	h.Unregister()
	if _, ok := <-h.Pressed; ok {
		t.Fatal("Pressed should be closed after Unregister")
	}
}
