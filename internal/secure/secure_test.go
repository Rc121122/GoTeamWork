package secure

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tlsServer(t *testing.T, id *Identity) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ok")
	}))
	srv.TLS = ServerConfig(id)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func get(srv *httptest.Server, cfg *tls.Config) error {
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 5 * time.Second}
	resp, err := c.Get(srv.URL)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func TestPinnedConnection(t *testing.T) {
	id, err := NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, _ := NewEphemeralIdentity()
	srv := tlsServer(t, id)

	var seen Fingerprint
	if err := get(srv, ClientConfig(ExactPin(id.Fingerprint), func(f Fingerprint) { seen = f })); err != nil {
		t.Fatalf("exact pin rejected the right host: %v", err)
	}
	if seen != id.Fingerprint {
		t.Fatal("seen callback not called with the fingerprint")
	}
	err = get(srv, ClientConfig(ExactPin(other.Fingerprint), nil))
	if !IsPinMismatch(err) {
		t.Fatalf("wrong pin: err = %v, want pin mismatch", err)
	}
	if err := get(srv, ClientConfig(PrefixPin{Prefix: id.Fingerprint[:7], Bits: 50}, nil)); err != nil {
		t.Fatalf("prefix pin rejected the right host: %v", err)
	}
	err = get(srv, ClientConfig(PrefixPin{Prefix: other.Fingerprint[:7], Bits: 50}, nil))
	if !IsPinMismatch(err) {
		t.Fatalf("wrong prefix: err = %v", err)
	}
}

func TestTLS12IsRefused(t *testing.T) {
	id, _ := NewEphemeralIdentity()
	srv := tlsServer(t, id)
	cfg := ClientConfig(ExactPin(id.Fingerprint), nil)
	cfg.MinVersion, cfg.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	if err := get(srv, cfg); err == nil {
		t.Fatal("TLS 1.2 connection accepted")
	}
}

func TestPrefixPinBits(t *testing.T) {
	var fp Fingerprint
	fp[0], fp[1] = 0xAB, 0b1011_0000
	cases := []struct {
		pin PrefixPin
		ok  bool
	}{
		{PrefixPin{[]byte{0xAB, 0b1011_1111}, 12}, true},  // only top 4 bits of byte 2 count
		{PrefixPin{[]byte{0xAB, 0b1010_0000}, 12}, false}, // differs within the 12 bits
		{PrefixPin{[]byte{0xAB}, 16}, false},              // prefix shorter than bits
		{PrefixPin{[]byte{0xAB}, 0}, false},
	}
	for i, c := range cases {
		if err := c.pin.Check(fp); (err == nil) != c.ok {
			t.Errorf("case %d: err = %v", i, err)
		}
	}
}

func TestIdentityPersistsAndRenewsWithSameKey(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.Fingerprint != b.Fingerprint {
		t.Fatal("fingerprint changed across restarts")
	}
	info, _ := os.Stat(filepath.Join(dir, "host-key.pem"))
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("key file is readable by others: %v", info.Mode())
	}
	// Corrupt cert: a new identity is created rather than failing.
	os.WriteFile(filepath.Join(dir, "host-cert.pem"), []byte("junk"), 0o644)
	c, err := LoadOrCreateIdentity(dir)
	if err != nil || c.Fingerprint == a.Fingerprint {
		t.Fatalf("corrupt identity not replaced: %v", err)
	}
}

func TestFingerprintFormatting(t *testing.T) {
	id, _ := NewEphemeralIdentity()
	got, err := ParseFingerprint(id.Fingerprint.Hex())
	if err != nil || got != id.Fingerprint {
		t.Fatal("hex round trip failed")
	}
	if _, err := ParseFingerprint("zz"); err == nil {
		t.Fatal("bad hex accepted")
	}
	if s := id.Fingerprint.Short(); len(s) != 14 || s[4] != '-' {
		t.Fatalf("Short = %q", s)
	}
}

func TestProbeFingerprint(t *testing.T) {
	id, _ := NewEphemeralIdentity()
	srv := tlsServer(t, id)
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fp, err := ProbeFingerprint(conn)
	if err != nil || fp != id.Fingerprint {
		t.Fatalf("ProbeFingerprint = %v, %v", fp, err)
	}
}
