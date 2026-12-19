package discovery

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/grandcat/zeroconf"
)

func TestSubnetHosts(t *testing.T) {
	hosts := SubnetHosts(netip.MustParsePrefix("192.168.1.10/24"), 22)
	if len(hosts) != 253 { // 254 usable minus our own address
		t.Fatalf("got %d hosts", len(hosts))
	}
	if hosts[0] != netip.MustParseAddr("192.168.1.1") || hosts[len(hosts)-1] != netip.MustParseAddr("192.168.1.254") {
		t.Fatalf("range %v..%v", hosts[0], hosts[len(hosts)-1])
	}
	for _, h := range hosts {
		if h == netip.MustParseAddr("192.168.1.10") {
			t.Fatal("own address included")
		}
	}
	// A /16 is narrowed to a /22 around our address.
	wide := SubnetHosts(netip.MustParsePrefix("10.0.5.7/16"), 22)
	if len(wide) != 1021 || !netip.MustParsePrefix("10.0.4.0/22").Contains(wide[0]) {
		t.Fatalf("wide: %d hosts starting %v", len(wide), wide[0])
	}
	if got := SubnetHosts(netip.MustParsePrefix("10.0.0.1/32"), 22); len(got) != 0 {
		t.Fatalf("/32 gave %v", got)
	}
}

func TestFromEntry(t *testing.T) {
	e := &zeroconf.ServiceEntry{
		ServiceRecord: zeroconf.ServiceRecord{Instance: `Rick\'s\ Mac`},
		Port:          47821,
		Text:          []string{"v=2", "name=Rick's Mac", "fp=AB12CD"},
		AddrIPv4:      []net.IP{net.ParseIP("192.168.1.5")},
		AddrIPv6:      []net.IP{net.ParseIP("fe80::1"), net.ParseIP("fd00::5")},
	}
	h := fromEntry(e)
	if h.Name != "Rick's Mac" || h.Fingerprint != "AB12CD" || h.Address != "192.168.1.5:47821" {
		t.Fatalf("host = %+v", h)
	}
	if len(h.Addresses) != 2 || h.Addresses[1] != "[fd00::5]:47821" {
		t.Fatalf("addresses = %v (link-local must be skipped)", h.Addresses)
	}
}

func TestProbeUsesCheck(t *testing.T) {
	// Probe the real interfaces but accept nothing; it must finish quickly.
	start := time.Now()
	got := Probe(context.Background(), 47821, 50*time.Millisecond, func(context.Context, string) (Host, bool) {
		return Host{}, false
	})
	if len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("probe too slow")
	}
}

func TestInstanceNames(t *testing.T) {
	if got := sanitizeInstance("  "); got != "GoTeamWork" {
		t.Fatalf("blank = %q", got)
	}
	long := sanitizeInstance(string(make([]byte, 100)))
	if len(long) > 63 {
		t.Fatal("instance too long")
	}
	if got := unescapeInstance(`a\.b\ c`); got != "a.b c" {
		t.Fatalf("unescape = %q", got)
	}
}
