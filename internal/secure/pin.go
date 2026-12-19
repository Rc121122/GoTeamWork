package secure

import (
	"bytes"
	"crypto/tls"
	"errors"
)

// ErrPinMismatch means the host presented a different key than expected.
// Either it is not the host the user meant, or someone is intercepting the
// connection. The app must stop and tell the user, never retry insecurely.
var ErrPinMismatch = errors.New("the host's security key does not match")

// Pin decides whether a server key is acceptable.
type Pin interface {
	// Check returns nil if fp is acceptable.
	Check(fp Fingerprint) error
}

// ExactPin accepts exactly one fingerprint. Clients use it after the first
// successful connection, so later connections are checked against all 256
// bits.
type ExactPin Fingerprint

func (p ExactPin) Check(fp Fingerprint) error {
	if Fingerprint(p) != fp {
		return ErrPinMismatch
	}
	return nil
}

// PrefixPin accepts fingerprints that start with the given bits. It is what a
// join code carries: enough bits to make forging a matching key impractical,
// few enough to type.
type PrefixPin struct {
	Prefix []byte
	Bits   int
}

func (p PrefixPin) Check(fp Fingerprint) error {
	if p.Bits <= 0 || p.Bits > len(fp)*8 || len(p.Prefix)*8 < p.Bits {
		return errors.New("invalid pin")
	}
	full := p.Bits / 8
	if !bytes.Equal(fp[:full], p.Prefix[:full]) {
		return ErrPinMismatch
	}
	if rem := p.Bits % 8; rem != 0 {
		mask := byte(0xFF << (8 - rem))
		if fp[full]&mask != p.Prefix[full]&mask {
			return ErrPinMismatch
		}
	}
	return nil
}

// ClientConfig returns a TLS 1.3-only client configuration that accepts the
// server only if its key passes pin. The usual CA check is replaced, not
// skipped: VerifyConnection runs on every handshake, including resumptions.
// seen, if not nil, receives the server's fingerprint after a successful
// check, so the caller can upgrade to an ExactPin.
func ClientConfig(pin Pin, seen func(Fingerprint)) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// Standard verification needs a CA; our trust comes from the pin.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("host sent no certificate")
			}
			fp := FingerprintOf(cs.PeerCertificates[0])
			if err := pin.Check(fp); err != nil {
				return err
			}
			if seen != nil {
				seen(fp)
			}
			return nil
		},
	}
}

// ProbeFingerprint connects with no pin at all and returns the fingerprint
// the server presents. It is only for display (for example to compare codes
// before trusting a host); nothing learned this way may be trusted.
func ProbeFingerprint(conn *tls.Conn) (Fingerprint, error) {
	if err := conn.Handshake(); err != nil {
		return Fingerprint{}, err
	}
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return Fingerprint{}, errors.New("no certificate")
	}
	return FingerprintOf(certs[0]), nil
}

// IsPinMismatch reports whether err (possibly wrapped by net/http) came from
// a failed pin check.
func IsPinMismatch(err error) bool {
	if errors.Is(err, ErrPinMismatch) {
		return true
	}
	var verr *tls.CertificateVerificationError
	return errors.As(err, &verr) && errors.Is(verr.Err, ErrPinMismatch)
}
