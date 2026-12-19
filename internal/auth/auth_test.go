package auth

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func newTokens(t *testing.T) *Tokens {
	t.Helper()
	tk, err := New([]byte(strings.Repeat("k", 32)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func TestIssueAndVerify(t *testing.T) {
	tk := newTokens(t)
	tok, err := tk.Issue("user_1")
	if err != nil {
		t.Fatal(err)
	}
	id, err := tk.Verify(tok)
	if err != nil || id != "user_1" {
		t.Fatalf("Verify = %q, %v", id, err)
	}
}

func TestRejectsShortSecret(t *testing.T) {
	if _, err := New([]byte("short"), 0); err == nil {
		t.Fatal("expected error for short secret")
	}
}

func TestVerifyRejectsBadTokens(t *testing.T) {
	tk := newTokens(t)
	other, _ := New([]byte(strings.Repeat("x", 32)), time.Hour)
	forged, _ := other.Issue("user_1")

	none := jwt.NewWithClaims(jwt.SigningMethodNone, claims{UserID: "user_1",
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}})
	noneTok, _ := none.SignedString(jwt.UnsafeAllowNoneSignatureType)

	noExp := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{UserID: "user_1"})
	noExpTok, _ := noExp.SignedString(tk.secret)

	cases := map[string]string{
		"empty":         "",
		"garbage":       "not-a-jwt",
		"other secret":  forged,
		"alg none":      noneTok,
		"no expiration": noExpTok,
	}
	for name, tok := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := tk.Verify(tok); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestVerifyRejectsExpired(t *testing.T) {
	tk := newTokens(t)
	start := time.Now()
	tk.now = func() time.Time { return start }
	tok, _ := tk.Issue("user_1")
	tk.now = func() time.Time { return start.Add(2 * time.Hour) }
	if _, err := tk.Verify(tok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("err = %v, want ErrInvalidToken", err)
	}
}

func TestBearerToken(t *testing.T) {
	cases := map[string]struct {
		header string
		want   string
		ok     bool
	}{
		"valid":        {"Bearer abc", "abc", true},
		"lowercase":    {"bearer abc", "abc", true},
		"extra spaces": {"  Bearer   abc  ", "abc", true},
		"missing":      {"", "", false},
		"basic":        {"Basic abc", "", false},
		"no token":     {"Bearer ", "", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			if c.header != "" {
				r.Header.Set("Authorization", c.header)
			}
			got, err := BearerToken(r)
			if (err == nil) != c.ok || got != c.want {
				t.Fatalf("BearerToken = %q, %v", got, err)
			}
		})
	}
}
