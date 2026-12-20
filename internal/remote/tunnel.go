//go:build !nointernet

package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

// Available reports whether this build can share over the internet.
const Available = true

// Region describes a relay. Tests pass their own; the app uses the nearest
// public one.
type Region = tailcfg.DERPRegion

// Config adjusts a Host.
type Config struct {
	// Dir keeps the tunnel's keys, so the address stays the same across
	// restarts, like the join code.
	Dir string
	// Logf receives debug output; nil discards it.
	Logf Logf
	// Region, if set, is the relay to use instead of the nearest public
	// one. Tests run their own.
	Region *Region
}

// Host is a tunnel endpoint that accepts guests.
type Host struct {
	srv *tailcat.Server
	ln  net.Listener
}

const keyFile = "tailcat-key.json"

type savedKeys struct {
	Node      key.NodePrivate      `json:"node"`
	Preshared tailcat.PresharedKey `json:"preshared"`
}

func loadOrCreateKeys(dir string) (savedKeys, error) {
	var k savedKeys
	path := filepath.Join(dir, keyFile)
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &k) == nil && !k.Node.IsZero() && !k.Preshared.IsZero() {
			return k, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return k, err
	}
	k = savedKeys{Node: key.NewNode(), Preshared: tailcat.NewPresharedKey()}
	b, err := json.Marshal(k)
	if err != nil {
		return k, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return k, err
	}
	return k, os.WriteFile(path, b, 0o600)
}

// ResetKeys forgets the saved keys, so the next Host gets a new address and
// the old one stops working.
func ResetKeys(dir string) error {
	err := os.Remove(filepath.Join(dir, keyFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func logf(f Logf) func(string, ...any) {
	if f == nil {
		return func(string, ...any) {}
	}
	return f
}

// StartHost connects to the relay and starts accepting guests. It needs the
// internet for the first contact, and fails if the relay cannot be reached.
func StartHost(ctx context.Context, cfg Config) (*Host, error) {
	keys, err := loadOrCreateKeys(cfg.Dir)
	if err != nil {
		return nil, fmt.Errorf("could not keep the internet key: %w", err)
	}
	srv := &tailcat.Server{
		Key:          keys.Node,
		PresharedKey: keys.Preshared,
		Logf:         logf(cfg.Logf),
		Region:       cfg.Region,
	}
	ln, err := srv.Listen(ctx, "tcp", fmt.Sprintf(":%d", Port))
	if err != nil {
		srv.Close()
		return nil, fmt.Errorf("could not reach the internet relay: %w", err)
	}
	return &Host{srv: srv, ln: ln}, nil
}

// Listener accepts guests' connections from the tunnel.
func (h *Host) Listener() net.Listener { return h.ln }

// Address is what guests need to reach the host. It is a secret.
func (h *Host) Address() string { return string(h.srv.TailcatAddr()) }

// Close stops accepting guests and drops the tunnels.
func (h *Host) Close() error {
	h.ln.Close()
	return h.srv.Close()
}

// IsAddress reports whether s looks like a tailcat address.
func IsAddress(s string) bool {
	if !strings.HasPrefix(s, Prefix) {
		return false
	}
	_, err := tailcat.ParseAddr(tailcat.Addr(s))
	return err == nil
}

// Dialer opens connections to a host through its tunnel. The tunnel comes
// up on the first dial.
type Dialer struct {
	mu sync.Mutex
	cl *tailcat.Client
}

// NewDialer checks addr and prepares a tunnel to it.
func NewDialer(addr string, l Logf) (*Dialer, error) {
	if !IsAddress(addr) {
		return nil, errors.New("this is not a valid internet invite")
	}
	cl := tailcat.NewClient(tailcat.Addr(addr))
	cl.Logf = logf(l)
	return &Dialer{cl: cl}, nil
}

// DialContext connects to the host. The network address is ignored: the
// tunnel has one destination.
func (d *Dialer) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	d.mu.Lock()
	cl := d.cl
	d.mu.Unlock()
	if cl == nil {
		return nil, net.ErrClosed
	}
	c, err := cl.DialTCPPort(ctx, Port)
	if err != nil {
		return nil, fmt.Errorf("could not reach the host over the internet: %w", err)
	}
	return c, nil
}

// Close drops the tunnel.
func (d *Dialer) Close() error {
	d.mu.Lock()
	cl := d.cl
	d.cl = nil
	d.mu.Unlock()
	if cl == nil {
		return nil
	}
	return cl.Close()
}
