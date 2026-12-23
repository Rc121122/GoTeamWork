//go:build !darwin && !windows

package clipboard

func changeCount() (uint64, bool) { return 0, false }
