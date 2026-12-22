//go:build !darwin && !windows

package clipboard

func writeFiles([]string) error { return ErrNoFileCopy }
