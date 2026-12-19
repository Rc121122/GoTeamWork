package cursor

import "testing"

func TestPositionDoesNotCrash(t *testing.T) {
	// Without a display ok is false; with one the call must still return.
	x, y, ok := Position()
	t.Logf("x=%d y=%d ok=%v", x, y, ok)
}
