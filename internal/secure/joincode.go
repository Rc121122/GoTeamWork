package secure

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A join code is what the host shows and a joining user types, for example
// "K7Q4-9XMP-2D4F-8HJR". Its 80 bits hold two things:
//
//   - the first 50 bits of the host's key fingerprint, so the client can tell
//     it reached the real host and not an impostor on the network, and
//   - a 30-bit secret, so only people who can see the code can register.
//
// 50 bits is far beyond what an attacker can forge on the spot: they would
// need to generate about 2^50 keys to find one whose fingerprint matches.
// After the first connection the client pins all 256 bits.
//
// The code uses Crockford's base32 alphabet, which has no I, L, O or U, so
// codes are easy to read aloud and typing mistakes are caught.
const (
	fpBits     = 50
	secretBits = 30
	codeChars  = (fpBits + secretBits) / 5
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// ErrBadCode means the text is not a well-formed join code.
var ErrBadCode = errors.New("that is not a valid join code")

// JoinCode is a parsed join code.
type JoinCode struct {
	pin    PrefixPin
	secret uint32
}

// NewJoinCode builds the code for a host fingerprint and secret.
func NewJoinCode(fp Fingerprint, secret uint32) JoinCode {
	return JoinCode{pin: PrefixPin{Prefix: append([]byte(nil), fp[:7]...), Bits: fpBits}, secret: secret & (1<<secretBits - 1)}
}

// Pin returns the fingerprint check carried by the code.
func (c JoinCode) Pin() Pin { return c.pin }

// String formats the code in groups of four.
func (c JoinCode) String() string {
	// 80 bits: fp prefix in the top 50, secret in the low 30.
	var b [10]byte
	copy(b[:], c.pin.Prefix[:7])
	b[6] &= 0xC0 // keep only the 2 high bits of byte 7 (48+2 = 50)
	hi := binary.BigEndian.Uint64(b[:8])
	lo := binary.BigEndian.Uint16(b[8:])
	hi |= uint64(c.secret >> 16)
	lo |= uint16(c.secret)
	binary.BigEndian.PutUint64(b[:8], hi)
	binary.BigEndian.PutUint16(b[8:], lo)

	var sb strings.Builder
	var acc uint64
	var accBits uint
	n := 0
	for _, by := range b {
		acc = acc<<8 | uint64(by)
		accBits += 8
		for accBits >= 5 {
			accBits -= 5
			if n > 0 && n%4 == 0 {
				sb.WriteByte('-')
			}
			sb.WriteByte(crockford[(acc>>accBits)&31])
			n++
		}
	}
	return sb.String()
}

// ParseJoinCode reads a code typed by a user. Spaces, dashes and case are
// ignored, and the letters people confuse (O/0, I/L/1) are accepted.
func ParseJoinCode(s string) (JoinCode, error) {
	var vals []byte
	for _, r := range strings.ToUpper(s) {
		switch r {
		case ' ', '-', '\t':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		i := strings.IndexRune(crockford, r)
		if i < 0 {
			return JoinCode{}, ErrBadCode
		}
		vals = append(vals, byte(i))
	}
	if len(vals) != codeChars {
		return JoinCode{}, ErrBadCode
	}
	var b [10]byte
	var acc uint64
	var accBits uint
	j := 0
	for _, v := range vals {
		acc = acc<<5 | uint64(v)
		accBits += 5
		for accBits >= 8 {
			accBits -= 8
			b[j] = byte(acc >> accBits)
			j++
		}
	}
	secret := uint32(b[6]&0x3F)<<24 | uint32(b[7])<<16 | uint32(b[8])<<8 | uint32(b[9])
	prefix := append([]byte(nil), b[:7]...)
	prefix[6] &= 0xC0
	return JoinCode{pin: PrefixPin{Prefix: prefix, Bits: fpBits}, secret: secret}, nil
}

// Gate is the host's side of join codes: it holds the current secret and
// rejects wrong codes, with a lockout against guessing.
type Gate struct {
	mu       sync.Mutex
	fp       Fingerprint
	secret   uint32
	path     string // where the secret is kept; empty for an in-memory gate
	failures []time.Time
	now      func() time.Time
}

// Lockout policy: after maxFailures wrong codes within failureWindow, every
// attempt is refused until the window passes. With a 30-bit secret that
// keeps guessing hopeless (about a century of attempts on average).
const (
	maxFailures   = 10
	failureWindow = time.Minute
)

// ErrLocked means too many wrong codes were tried recently.
var ErrLocked = errors.New("too many wrong join codes; try again in a minute")

// NewGate returns a gate with a fresh random secret.
func NewGate(fp Fingerprint) (*Gate, error) {
	g := &Gate{fp: fp, now: time.Now}
	return g, g.Rotate()
}

// joinSecretFile keeps the host's join secret between runs, so the code
// people were given keeps working after the host restarts.
const joinSecretFile = "join-secret"

// LoadOrCreateGate returns a gate whose secret is kept in dir. The same code
// stays valid across restarts until Rotate is called.
func LoadOrCreateGate(dir string, fp Fingerprint) (*Gate, error) {
	g := &Gate{fp: fp, now: time.Now, path: filepath.Join(dir, joinSecretFile)}
	if raw, err := os.ReadFile(g.path); err == nil {
		v, perr := strconv.ParseUint(strings.TrimSpace(string(raw)), 16, 32)
		if perr == nil && v < 1<<secretBits {
			g.secret = uint32(v)
			return g, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return g, g.Rotate()
}

// Rotate replaces the secret, invalidating the old code for new users.
// Users already connected stay connected.
func (g *Gate) Rotate() error {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	secret := binary.BigEndian.Uint32(b[:]) & (1<<secretBits - 1)
	if g.path != "" {
		if err := os.MkdirAll(filepath.Dir(g.path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(g.path, []byte(strconv.FormatUint(uint64(secret), 16)+"\n"), 0o600); err != nil {
			return err
		}
	}
	g.mu.Lock()
	g.secret = secret
	g.mu.Unlock()
	return nil
}

// Code returns the current join code.
func (g *Gate) Code() JoinCode {
	g.mu.Lock()
	defer g.mu.Unlock()
	return NewJoinCode(g.fp, g.secret)
}

// Admit checks a code presented by a new user.
func (g *Gate) Admit(code string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	kept := g.failures[:0]
	for _, t := range g.failures {
		if now.Sub(t) < failureWindow {
			kept = append(kept, t)
		}
	}
	g.failures = kept
	if len(g.failures) >= maxFailures {
		return ErrLocked
	}
	jc, err := ParseJoinCode(code)
	ok := err == nil &&
		subtle.ConstantTimeEq(int32(jc.secret), int32(g.secret)) == 1 &&
		jc.pin.Check(g.fp) == nil
	if !ok {
		g.failures = append(g.failures, now)
		return ErrBadCode
	}
	return nil
}
