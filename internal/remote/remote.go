// Package remote lets people join a host over the internet, without port
// forwarding or accounts, using tailcat (github.com/tailscale/tailcat).
//
// Tailcat builds a WireGuard tunnel between two machines. Both sides first
// meet through a DERP relay run by Tailscale, then switch to a direct UDP
// path when the routers allow it (NAT traversal), staying on the relay
// otherwise. The host gets a "tailcat address" (tc...) that carries its
// public key and a pre-shared key; whoever has the address can open the
// tunnel, so it is a secret like the join code.
//
// GoTeamWork's own security does not change: inside the tunnel the guest
// still speaks TLS to the host, pins the host's key with the join code, and
// presents the join secret. The tunnel adds reachability and a second layer
// of encryption, not trust.
//
// Tailcat brings most of Tailscale's networking code with it and roughly
// doubles the app's size. Build with -tags nointernet for a LAN-only app
// without it; Available then reports false and the UI hides the option.
package remote

import "errors"

// Port is the port the host listens on inside the tunnel.
const Port = 47821

// Prefix starts every tailcat address.
const Prefix = "tc"

// Logf receives tailcat's debug output.
type Logf func(format string, args ...any)

// ErrUnavailable is returned by builds without internet support.
var ErrUnavailable = errors.New("this build of GoTeamWork works on the local network only")
