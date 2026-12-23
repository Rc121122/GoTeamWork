package secure

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJoinCodeRoundTrip(t *testing.T) {
	for i := 0; i < 50; i++ {
		id, _ := NewEphemeralIdentity()
		g, err := NewGate(id.Fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		code := g.Code().String()
		if len(code) != 19 || strings.Count(code, "-") != 3 {
			t.Fatalf("code %q has the wrong shape", code)
		}
		parsed, err := ParseJoinCode(code)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.secret != g.Code().secret {
			t.Fatalf("secret %d != %d", parsed.secret, g.Code().secret)
		}
		if err := parsed.Pin().Check(id.Fingerprint); err != nil {
			t.Fatalf("code does not pin its own host: %v", err)
		}
		other, _ := NewEphemeralIdentity()
		if parsed.Pin().Check(other.Fingerprint) == nil && other.Fingerprint != id.Fingerprint {
			t.Fatal("code accepted another host's key")
		}
	}
}

func TestParseIsForgiving(t *testing.T) {
	id, _ := NewEphemeralIdentity()
	g, _ := NewGate(id.Fingerprint)
	code := g.Code().String()
	messy := " " + strings.ToLower(strings.ReplaceAll(code, "-", " ")) + " "
	messy = strings.NewReplacer("0", "o", "1", "l").Replace(messy)
	if err := g.Admit(messy); err != nil {
		t.Fatalf("forgiving parse failed for %q: %v", messy, err)
	}
	for _, bad := range []string{"", "ABC", "UUUU-UUUU-UUUU-UUUU", code + "X"} {
		if _, err := ParseJoinCode(bad); !errors.Is(err, ErrBadCode) {
			t.Errorf("ParseJoinCode(%q) = %v", bad, err)
		}
	}
}

func TestGateRotationAndLockout(t *testing.T) {
	id, _ := NewEphemeralIdentity()
	g, _ := NewGate(id.Fingerprint)
	now := time.Unix(1000, 0)
	g.now = func() time.Time { return now }

	old := g.Code().String()
	g.Rotate()
	if g.Admit(old) == nil && g.Code().String() != old {
		t.Fatal("old code still admitted after rotation")
	}
	good := g.Code().String()
	for i := 0; i < maxFailures; i++ {
		g.Admit("0000-0000-0000-0000")
	}
	if err := g.Admit(good); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected lockout, got %v", err)
	}
	now = now.Add(failureWindow + time.Second)
	if err := g.Admit(good); err != nil {
		t.Fatalf("still locked after the window: %v", err)
	}
}

func TestCodeForOtherHostIsRefused(t *testing.T) {
	a, _ := NewEphemeralIdentity()
	b, _ := NewEphemeralIdentity()
	ga, _ := NewGate(a.Fingerprint)
	gb, _ := NewGate(b.Fingerprint)
	// Same secret, different host key: must be refused.
	gb.secret = ga.secret
	if err := ga.Admit(gb.Code().String()); err == nil {
		t.Fatal("code for another host was admitted")
	}
}

func TestGateKeepsSecretAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	id, err := NewEphemeralIdentity()
	if err != nil {
		t.Fatal(err)
	}
	g1, err := LoadOrCreateGate(dir, id.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	code := g1.Code().String()

	g2, err := LoadOrCreateGate(dir, id.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if g2.Code().String() != code {
		t.Fatalf("code changed after restart: %s -> %s", code, g2.Code())
	}
	if err := g2.Admit(code); err != nil {
		t.Fatalf("old code refused after restart: %v", err)
	}

	if err := g2.Rotate(); err != nil {
		t.Fatal(err)
	}
	g3, err := LoadOrCreateGate(dir, id.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if g3.Code().String() == code {
		t.Fatal("rotated code was not saved")
	}
	if err := g3.Admit(code); err == nil {
		t.Fatal("old code still accepted after rotation")
	}
	if fi, err := os.Stat(filepath.Join(dir, joinSecretFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode: %v %v", fi.Mode(), err)
	}
}
