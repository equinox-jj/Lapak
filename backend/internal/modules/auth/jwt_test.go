package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

func testSigner(t *testing.T, secret string) *signer {
	t.Helper()
	s, err := newSigner(config.Config{JWTSecret: secret})
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func TestAccessToken(t *testing.T) {
	s := testSigner(t, strings.Repeat("a", 32))
	session := uuid.New()
	sign := func(s *signer, at time.Time) string {
		token, err := s.sign(uuid.New(), session, at)
		if err != nil {
			t.Fatal(err)
		}

		return token
	}

	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims{
		Issuer:    issuer,
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		SessionID: session,
	}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}

	if got, err := s.sessionID(sign(s, time.Now())); err != nil || got != session {
		t.Errorf("valid token: got %v %v", got, err)
	}

	for name, token := range map[string]string{
		"empty":          "",
		"expired":        sign(s, time.Now().Add(-accessTTL-time.Second)),
		"another secret": sign(testSigner(t, strings.Repeat("b", 32)), time.Now()),
		"unsigned":       unsigned,
	} {
		if _, err := s.sessionID(token); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestSignerNeedsALongSecret(t *testing.T) {
	if _, err := newSigner(config.Config{JWTSecret: "short"}); err == nil {
		t.Error("accepted a short secret")
	}
}

func TestVerifyPassword(t *testing.T) {
	hash, err := hashPassword(t.Context(), "correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}

	for password, want := range map[string]bool{"correct-horse-battery": true, "wrong": false, "": false} {
		if got, err := verifyPassword(t.Context(), password, hash); err != nil || got != want {
			t.Errorf("%q: got %v %v", password, got, err)
		}
	}

	if _, err := verifyPassword(t.Context(), "x", "$2a$10$bcrypt"); err == nil {
		t.Error("accepted another hash format")
	}
}
