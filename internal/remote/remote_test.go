//go:build !nointernet

package remote_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/remote"
	"github.com/Rc121122/GoTeamWork/internal/remote/remotetest"
)

func TestTunnelRoundTripAndStableAddress(t *testing.T) {
	region := remotetest.Relay(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	h, err := remote.StartHost(ctx, remote.Config{Dir: dir, Region: region, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	addr := h.Address()
	if !remote.IsAddress(addr) {
		t.Fatalf("address %q not recognised", addr)
	}
	go func() {
		for {
			c, err := h.Listener().Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()

	d, err := remote.NewDialer(addr, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c, err := d.DialContext(ctx, "tcp", "ignored:1")
	if err != nil {
		t.Fatal(err)
	}
	msg := strings.Repeat("through the tunnel ", 1000)
	go io.WriteString(c, msg)
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil || string(got) != msg {
		t.Fatalf("echo = %v", err)
	}
	c.Close()
	h.Close()

	// The keys are kept, so a restarted host has the same address...
	h2, err := remote.StartHost(ctx, remote.Config{Dir: dir, Region: region, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if h2.Address() != addr {
		t.Fatal("address changed after restart")
	}
	h2.Close()
	// ...until they are reset.
	if err := remote.ResetKeys(dir); err != nil {
		t.Fatal(err)
	}
	h3, err := remote.StartHost(ctx, remote.Config{Dir: dir, Region: region, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer h3.Close()
	if h3.Address() == addr {
		t.Fatal("address did not change after reset")
	}
}

func TestIsAddress(t *testing.T) {
	for _, s := range []string{"", "192.168.1.5:47821", "tc", "tcnotbase64!!", "ABCD-EFGH-JKMN-PQRS"} {
		if remote.IsAddress(s) {
			t.Errorf("IsAddress(%q) = true", s)
		}
	}
	if _, err := remote.NewDialer("192.168.1.5", nil); err == nil {
		t.Error("NewDialer accepted a LAN address")
	}
}
