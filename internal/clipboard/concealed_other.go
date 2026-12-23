//go:build !darwin && !windows && !(linux && cgo)

package clipboard

func concealed() (bool, bool) { return false, false }
