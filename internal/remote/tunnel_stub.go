//go:build nointernet

package remote

import (
	"context"
	"net"
	"strings"
)

// Available reports whether this build can share over the internet.
const Available = false

// Region stands in for the relay description of the full build.
type Region struct{}

// Config adjusts a Host.
type Config struct {
	Dir    string
	Logf   Logf
	Region *Region
}

// Host is never created in this build.
type Host struct{}

// StartHost always fails in this build.
func StartHost(context.Context, Config) (*Host, error) { return nil, ErrUnavailable }

func (*Host) Listener() net.Listener { return nil }
func (*Host) Address() string        { return "" }
func (*Host) Close() error           { return nil }

// ResetKeys has nothing to reset in this build.
func ResetKeys(string) error { return nil }

// IsAddress recognises invites, so the app can say why it cannot use them.
func IsAddress(s string) bool { return strings.HasPrefix(s, Prefix) && len(s) > 40 }

// Dialer is never created in this build.
type Dialer struct{}

// NewDialer always fails in this build.
func NewDialer(string, Logf) (*Dialer, error) { return nil, ErrUnavailable }

func (*Dialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, ErrUnavailable
}
func (*Dialer) Close() error { return nil }
