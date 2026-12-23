//go:build !darwin && !windows && !(linux && cgo)

package cursor

func position() (int, int, bool) { return 0, 0, false }
