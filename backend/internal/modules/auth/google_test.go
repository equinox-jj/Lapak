package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	return key
}

// keyServer publishes keys like Google does.
type keyServer struct {
	id       string
	key      *rsa.PrivateKey
	down     bool
	requests int
}

func (s *keyServer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.requests++
	if s.down {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	encode := base64.RawURLEncoding.EncodeToString
	_, _ = fmt.Fprintf(w, `{"keys":[{"kty":"RSA","alg":"RS256","kid":%q,"n":%q,"e":%q}]}`,
		s.id, encode(s.key.N.Bytes()), encode(big.NewInt(int64(s.key.E)).Bytes()))
}

func newTestGoogle(t *testing.T, keys *keyServer) *google {
	t.Helper()
	server := httptest.NewServer(keys)
	t.Cleanup(server.Close)
	return newGoogle(config.Config{GoogleClientID: "lapak", GoogleKeysURL: server.URL})
}

func idToken(t *testing.T, id string, key any, method jwt.SigningMethod, changes jwt.MapClaims) string {
	t.Helper()
	c := jwt.MapClaims{
		"iss": "https://accounts.google.com", "aud": "lapak", "sub": "1", "exp": time.Now().Add(time.Hour).Unix(),
		"email": "budi@example.com", "email_verified": true, "name": "Budi",
	}
	for name, value := range changes {
		c[name] = value
		if value == nil {
			delete(c, name)
		}
	}

	token := jwt.NewWithClaims(method, c)
	token.Header["kid"] = id
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}

	return signed
}

func TestGoogleAccount(t *testing.T) {
	keys := &keyServer{id: "a", key: newKey(t)}
	g := newTestGoogle(t, keys)
	sign := func(changes jwt.MapClaims) string {
		return idToken(t, "a", keys.key, jwt.SigningMethodRS256, changes)
	}

	want := GoogleAccount{Subject: "1", Email: "budi@example.com", Name: "Budi"}
	for _, issuer := range []string{"https://accounts.google.com", "accounts.google.com"} {
		if got, err := g.account(t.Context(), sign(jwt.MapClaims{"iss": issuer})); err != nil || got != want {
			t.Errorf("%s: got %+v %v", issuer, got, err)
		}
	}

	public := keys.key.N.Bytes()
	for name, token := range map[string]string{
		"empty":            "",
		"other app":        sign(jwt.MapClaims{"aud": "other"}),
		"no audience":      sign(jwt.MapClaims{"aud": nil}),
		"other issuer":     sign(jwt.MapClaims{"iss": "https://evil.example"}),
		"expired":          sign(jwt.MapClaims{"exp": time.Now().Add(-time.Minute).Unix()}),
		"never expires":    sign(jwt.MapClaims{"exp": nil}),
		"no subject":       sign(jwt.MapClaims{"sub": nil}),
		"no email":         sign(jwt.MapClaims{"email": nil}),
		"other key":        idToken(t, "a", newKey(t), jwt.SigningMethodRS256, nil),
		"unknown key":      idToken(t, "b", keys.key, jwt.SigningMethodRS256, nil),
		"unsigned":         idToken(t, "a", jwt.UnsafeAllowNoneSignatureType, jwt.SigningMethodNone, nil),
		"public as secret": idToken(t, "a", public, jwt.SigningMethodHS256, nil),
	} {
		if _, err := g.account(t.Context(), token); !errors.Is(err, ErrGoogleFailed) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	for _, verified := range []any{false, nil} {
		token := sign(jwt.MapClaims{"email_verified": verified})
		if _, err := g.account(t.Context(), token); !errors.Is(err, ErrGoogleUnverified) {
			t.Errorf("verified %v: got %v", verified, err)
		}
	}

	if keys.requests != 1 {
		t.Errorf("asked for the keys %d times", keys.requests)
	}
}

func TestGoogleReplacesItsKeys(t *testing.T) {
	keys := &keyServer{id: "a", key: newKey(t)}
	g := newTestGoogle(t, keys)
	old := idToken(t, "a", keys.key, jwt.SigningMethodRS256, nil)
	if _, err := g.account(t.Context(), old); err != nil {
		t.Fatal(err)
	}

	keys.id, keys.key = "b", newKey(t)
	g.fetched = time.Now().Add(-googleKeysRetry - time.Second)
	if _, err := g.account(t.Context(), idToken(t, "b", keys.key, jwt.SigningMethodRS256, nil)); err != nil {
		t.Errorf("new key: %v", err)
	}

	if _, err := g.account(t.Context(), old); !errors.Is(err, ErrGoogleFailed) {
		t.Errorf("old key: got %v", err)
	}
}

func TestGoogleUnavailable(t *testing.T) {
	keys := &keyServer{id: "a", key: newKey(t), down: true}
	g := newTestGoogle(t, keys)
	token := idToken(t, "a", keys.key, jwt.SigningMethodRS256, nil)
	for range 2 {
		if _, err := g.account(t.Context(), token); !errors.Is(err, ErrGoogleUnavailable) {
			t.Errorf("got %v", err)
		}
	}

	if keys.requests != 1 {
		t.Errorf("asked for the keys %d times", keys.requests)
	}

	keys.down = false
	g.fetched = time.Now().Add(-googleKeysRetry - time.Second)
	if _, err := g.account(t.Context(), token); err != nil {
		t.Errorf("got %v after Google recovered", err)
	}

	off := newGoogle(config.Config{GoogleKeysURL: g.keysURL})
	if _, err := off.account(t.Context(), token); !errors.Is(err, ErrGoogleUnavailable) {
		t.Errorf("without a client ID: got %v", err)
	}
}
