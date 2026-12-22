//go:build !darwin && !windows && !(linux && cgo)

package hotkey

func register(Key, func()) (func(), error) { return nil, ErrUnsupported }
