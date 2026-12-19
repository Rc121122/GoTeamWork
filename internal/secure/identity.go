// Package secure provides the host's TLS identity and the client-side
// certificate pinning that replaces plain HTTP on the LAN.
//
// There is no certificate authority on a home or office network, so the host
// makes its own self-signed certificate. A self-signed certificate alone
// proves nothing; what makes the connection safe is that the client checks
// the certificate's fingerprint against a value it got through a channel an
// attacker cannot tamper with (a join code read off the host's screen, for
// example). This is "certificate pinning".
//
// We pin the public key (SPKI), not the whole certificate, so the host can
// renew its certificate without breaking existing pins as long as it keeps
// the same key.
package secure

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// Fingerprint is the SHA-256 of a certificate's SubjectPublicKeyInfo.
type Fingerprint [32]byte

// Hex returns the fingerprint as lowercase hex.
func (f Fingerprint) Hex() string { return hex.EncodeToString(f[:]) }

// Short returns the first 6 bytes as uppercase hex, grouped for reading
// aloud ("AB12-CD34-EF56"). It is for display only, never for checking.
func (f Fingerprint) Short() string {
	h := fmt.Sprintf("%X", f[:6])
	return h[0:4] + "-" + h[4:8] + "-" + h[8:12]
}

// ParseFingerprint parses the output of Hex.
func ParseFingerprint(s string) (Fingerprint, error) {
	var f Fingerprint
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(f) {
		return f, errors.New("invalid fingerprint")
	}
	copy(f[:], b)
	return f, nil
}

// FingerprintOf returns the SPKI fingerprint of cert.
func FingerprintOf(cert *x509.Certificate) Fingerprint {
	return sha256.Sum256(cert.RawSubjectPublicKeyInfo)
}

// Identity is the host's key pair and certificate.
type Identity struct {
	Cert        tls.Certificate
	Fingerprint Fingerprint
}

// certLifetime is how long a generated certificate is valid. Expiry does not
// matter for pinning (we check the key, not dates) but Go's TLS stack and
// some tools dislike certificates valid for decades.
const certLifetime = 397 * 24 * time.Hour

// LoadOrCreateIdentity reads the host identity from dir, creating it on first
// run. Keeping it across restarts keeps the fingerprint, and therefore every
// client's pin and the join code, stable. The key file is readable only by
// the current user.
func LoadOrCreateIdentity(dir string) (*Identity, error) {
	keyPath := filepath.Join(dir, "host-key.pem")
	certPath := filepath.Join(dir, "host-cert.pem")

	if id, err := loadIdentity(keyPath, certPath); err == nil {
		leaf := id.Cert.Leaf
		if time.Until(leaf.NotAfter) > 30*24*time.Hour {
			return id, nil
		}
		// Renew the certificate with the same key: pins stay valid.
		key, ok := id.Cert.PrivateKey.(*ecdsa.PrivateKey)
		if ok {
			return writeIdentity(dir, keyPath, certPath, key)
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return writeIdentity(dir, keyPath, certPath, key)
}

// NewEphemeralIdentity creates an identity that lives only in memory, for
// tests and for hosts that should not touch disk.
func NewEphemeralIdentity() (*Identity, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	certDER, err := selfSign(key)
	if err != nil {
		return nil, err
	}
	return identityFrom(certDER, key)
}

func selfSign(key *ecdsa.PrivateKey) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "GoTeamWork host"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(certLifetime),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"goteamwork.local"},
	}
	return x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
}

func identityFrom(certDER []byte, key *ecdsa.PrivateKey) (*Identity, error) {
	leaf, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, err
	}
	return &Identity{
		Cert:        tls.Certificate{Certificate: [][]byte{certDER}, PrivateKey: key, Leaf: leaf},
		Fingerprint: FingerprintOf(leaf),
	}, nil
}

func writeIdentity(dir, keyPath, certPath string, key *ecdsa.PrivateKey) (*Identity, error) {
	certDER, err := selfSign(key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0o644); err != nil {
		return nil, err
	}
	return identityFrom(certDER, key)
}

func loadIdentity(keyPath, certPath string) (*Identity, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("unexpected key type")
	}
	return identityFrom(pair.Certificate[0], key)
}

// ServerConfig returns a TLS 1.3-only server configuration for id.
func ServerConfig(id *Identity) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{id.Cert},
		MinVersion:   tls.VersionTLS13,
	}
}
