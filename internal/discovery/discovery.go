// Package discovery finds GoTeamWork hosts on the local network.
//
// Hosts announce themselves with mDNS/DNS-SD (the same mechanism AirPrint and
// AirDrop use, RFC 6762/6763) under their own service type, so clients can
// list them without typing an IP address. The old code registered a generic
// "_http._tcp" service that nothing ever browsed.
//
// Some networks (campus and office Wi-Fi in particular) block multicast. For
// those, Probe scans the local subnet and asks each address whether it is a
// GoTeamWork host.
package discovery

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
)

// Service is the DNS-SD service type GoTeamWork hosts announce.
const Service = "_goteamwork._tcp"

// Host is a host found on the network.
type Host struct {
	Name      string   `json:"name"`
	Address   string   `json:"address"`   // best "ip:port" to try first
	Addresses []string `json:"addresses"` // every "ip:port" seen
	// Fingerprint is a short form of the host's TLS certificate fingerprint,
	// if it announced one. It helps users tell hosts apart; it is not proof
	// of identity (anyone can announce anything).
	Fingerprint string `json:"fingerprint,omitempty"`
	Source      string `json:"source"` // "mdns" or "scan"
}

// Advertiser announces a host until Close.
type Advertiser struct{ srv *zeroconf.Server }

// Advertise announces name on port. txt entries are "key=value" strings.
func Advertise(name string, port int, txt []string) (*Advertiser, error) {
	instance := sanitizeInstance(name)
	srv, err := zeroconf.Register(instance, Service, "local.", port, txt, nil)
	if err != nil {
		return nil, err
	}
	return &Advertiser{srv: srv}, nil
}

// Close stops announcing.
func (a *Advertiser) Close() {
	if a != nil && a.srv != nil {
		a.srv.Shutdown()
	}
}

// Browse listens for hosts for the given duration.
func Browse(ctx context.Context, wait time.Duration) ([]Host, error) {
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	found := make(chan *zeroconf.ServiceEntry, 16)
	if err := resolver.Browse(ctx, Service, "local.", found); err != nil {
		return nil, err
	}
	byKey := map[string]*Host{}
	var order []string
	for {
		select {
		case <-ctx.Done():
			out := make([]Host, 0, len(order))
			for _, k := range order {
				out = append(out, *byKey[k])
			}
			return out, nil
		case e, ok := <-found:
			if !ok {
				found = nil
				continue
			}
			h := fromEntry(e)
			if h.Address == "" {
				continue
			}
			key := e.Instance + "|" + e.HostName
			if old, ok := byKey[key]; ok {
				for _, a := range h.Addresses {
					if !slices.Contains(old.Addresses, a) {
						old.Addresses = append(old.Addresses, a)
					}
				}
				continue
			}
			byKey[key] = &h
			order = append(order, key)
		}
	}
}

func fromEntry(e *zeroconf.ServiceEntry) Host {
	h := Host{Name: unescapeInstance(e.Instance), Source: "mdns"}
	for _, t := range e.Text {
		if k, v, ok := strings.Cut(t, "="); ok {
			switch k {
			case "name":
				h.Name = v
			case "fp":
				h.Fingerprint = v
			}
		}
	}
	// Prefer private IPv4, then other IPv4, then IPv6.
	for _, ip := range e.AddrIPv4 {
		h.Addresses = append(h.Addresses, net.JoinHostPort(ip.String(), strconv.Itoa(e.Port)))
	}
	for _, ip := range e.AddrIPv6 {
		if ip.IsLinkLocalUnicast() {
			continue // needs a zone; rarely reachable from a URL
		}
		h.Addresses = append(h.Addresses, net.JoinHostPort(ip.String(), strconv.Itoa(e.Port)))
	}
	if len(h.Addresses) > 0 {
		h.Address = h.Addresses[0]
	}
	return h
}

// sanitizeInstance keeps an instance name valid for DNS-SD (max 63 bytes).
func sanitizeInstance(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "GoTeamWork"
	}
	b := []byte(name)
	if len(b) > 63 {
		b = b[:63]
	}
	return strings.ToValidUTF8(string(b), "")
}

// unescapeInstance undoes zeroconf's backslash escaping of spaces and dots.
func unescapeInstance(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

// CheckFunc asks one address whether it is a GoTeamWork host.
type CheckFunc func(ctx context.Context, addr string) (Host, bool)

// Probe scans the local IPv4 subnets (up to /22, about 1000 addresses) on
// port and returns the hosts check accepts. It is the fallback when mDNS is
// blocked.
func Probe(ctx context.Context, port int, perAddr time.Duration, check CheckFunc) []Host {
	targets := localTargets(port)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu    sync.Mutex
		found []Host
		wg    sync.WaitGroup
		sem   = make(chan struct{}, 64)
	)
	for _, addr := range targets {
		select {
		case <-ctx.Done():
		case sem <- struct{}{}:
			wg.Add(1)
			go func(addr string) {
				defer func() { <-sem; wg.Done() }()
				actx, acancel := context.WithTimeout(ctx, perAddr)
				defer acancel()
				if h, ok := check(actx, addr); ok {
					h.Source = "scan"
					if h.Address == "" {
						h.Address = addr
						h.Addresses = []string{addr}
					}
					mu.Lock()
					found = append(found, h)
					mu.Unlock()
				}
			}(addr)
		}
	}
	wg.Wait()
	return found
}

// localTargets lists host addresses on this machine's private IPv4 subnets,
// excluding its own addresses.
func localTargets(port int) []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			pfx, err := netip.ParsePrefix(a.String())
			if err != nil || !pfx.Addr().Is4() || !pfx.Addr().IsPrivate() {
				continue
			}
			for _, t := range SubnetHosts(pfx, 22) {
				s := net.JoinHostPort(t.String(), strconv.Itoa(port))
				if !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// SubnetHosts returns the usable host addresses of pfx, excluding pfx's own
// address, the network and broadcast addresses. Prefixes wider than minBits
// are narrowed to minBits around the address, to bound the scan.
func SubnetHosts(pfx netip.Prefix, minBits int) []netip.Addr {
	self := pfx.Addr()
	if pfx.Bits() < minBits {
		pfx = netip.PrefixFrom(self, minBits)
	}
	pfx = pfx.Masked()
	if pfx.Bits() >= 31 {
		return nil
	}
	var out []netip.Addr
	first := pfx.Addr().Next()
	for a := first; pfx.Contains(a); a = a.Next() {
		if !pfx.Contains(a.Next()) {
			break // broadcast
		}
		if a != self {
			out = append(out, a)
		}
	}
	return out
}

// String formats a host for logs.
func (h Host) String() string { return fmt.Sprintf("%s (%s via %s)", h.Name, h.Address, h.Source) }
