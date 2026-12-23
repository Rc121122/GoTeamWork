//go:build !darwin && !windows

package overlay

func enter(Request) bool { return false }
func exit()              {}
func installReopen()     {}
