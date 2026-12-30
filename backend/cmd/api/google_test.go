//go:build integration

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// googleClient is a client whose API trusts a test key instead of Google's.
type googleClient struct {
	*client
	key *rsa.PrivateKey
}

func newGoogleClient(t *testing.T) googleClient {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		encode := base64.RawURLEncoding.EncodeToString
		_, _ = fmt.Fprintf(w, `{"keys":[{"kty":"RSA","kid":"test","n":%q,"e":%q}]}`,
			encode(key.N.Bytes()), encode(big.NewInt(int64(key.E)).Bytes()))
	}))
	t.Cleanup(keys.Close)

	t.Setenv("GOOGLE_CLIENT_ID", "lapak-test")
	t.Setenv("GOOGLE_KEYS_URL", keys.URL)
	return googleClient{client: newClient(t), key: key}
}

func (g googleClient) google(subject, email string) *httptest.ResponseRecorder {
	g.t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": "https://accounts.google.com", "aud": "lapak-test", "sub": subject,
		"exp": time.Now().Add(time.Hour).Unix(), "email": email, "email_verified": true, "name": "Siti",
	})
	token.Header["kid"] = "test"
	signed, err := token.SignedString(g.key)
	if err != nil {
		g.t.Fatal(err)
	}

	return g.post("google", "", `{"idToken":"`+signed+`","deviceName":"Pixel 9"}`)
}

func TestGoogleCreatesAnAccount(t *testing.T) {
	g := newGoogleClient(t)
	subject, email := uuid.NewString(), "new-"+g.email
	first := g.tokens(g.google(subject, email))

	p := g.profile(g.send("GET", "/v1/me", first.AccessToken, ""))
	if p.Email != email || p.FullName != "Siti" || !p.EmailVerified || len(p.Roles) != 1 ||
		p.Roles[0].Code != "customer" {
		t.Errorf("got %+v", p)
	}

	g.tokens(g.refresh(first.RefreshToken))
	g.expect(g.login(email, ""), 401, "INVALID_CREDENTIALS") // it has no password
	register := `{"email":"` + email + `","password":"` + password + `","fullName":"X"}`
	g.expect(g.post("register", "", register), 409, "EMAIL_TAKEN")

	// The subject decides who it is, also after the email changed at Google.
	again := g.tokens(g.google(subject, "renamed-"+g.email))
	if got := g.profile(g.send("GET", "/v1/me", again.AccessToken, "")); got.Id != p.Id || got.Email != email {
		t.Errorf("got %+v", got)
	}
}

func TestGoogleLinksAVerifiedAccount(t *testing.T) {
	g := newGoogleClient(t)
	g.exec(`UPDATE users SET email_verified_at = now() WHERE email = $1`, g.email)
	before := g.tokens(g.login(g.email, password))
	tokens := g.tokens(g.google(uuid.NewString(), g.email))

	want := g.profile(g.send("GET", "/v1/me", before.AccessToken, "")) // still signed in
	if got := g.profile(g.send("GET", "/v1/me", tokens.AccessToken, "")); got.Id != want.Id || got.FullName != "Budi" {
		t.Errorf("got %+v, want %+v", got, want)
	}

	g.tokens(g.login(g.email, password))
}

// Someone registers the address of another person and waits for them to sign in.
func TestGoogleTakesOverAnUnverifiedAccount(t *testing.T) {
	g := newGoogleClient(t)
	attacker := g.tokens(g.login(g.email, password))
	owner := g.tokens(g.google(uuid.NewString(), g.email))

	g.expect(g.send("GET", "/v1/me", attacker.AccessToken, ""), 401, "UNAUTHORIZED")
	g.expect(g.refresh(attacker.RefreshToken), 401, "UNAUTHORIZED")
	g.expect(g.login(g.email, password), 401, "INVALID_CREDENTIALS")
	if p := g.profile(g.send("GET", "/v1/me", owner.AccessToken, "")); !p.EmailVerified {
		t.Errorf("got %+v", p)
	}
}

func TestGoogleRefusals(t *testing.T) {
	g := newGoogleClient(t)
	g.expect(g.post("google", "", `{"idToken":"x"}`), 401, "INVALID_CREDENTIALS")

	linked, unlinked := uuid.NewString(), uuid.NewString()
	g.tokens(g.google(linked, g.email))
	for _, subject := range []string{linked, unlinked} {
		g.newIP()
		g.setStatus("suspended")
		g.expect(g.google(subject, g.email), 403, "ACCOUNT_SUSPENDED")
		g.setStatus("deleted")
		g.expect(g.google(subject, g.email), 401, "INVALID_CREDENTIALS")
	}

	g.setStatus("active")
	g.newIP()
	for range 5 {
		g.tokens(g.google(linked, g.email))
	}

	g.expect(g.google(linked, g.email), 429, "RATE_LIMITED")
}

func TestGoogleIsOffWithoutAClientID(t *testing.T) {
	c := newClient(t)
	c.expect(c.post("google", "", `{"idToken":"x"}`), 503, "SERVICE_UNAVAILABLE")
}

func TestFirstGoogleSignInsAtTheSameTime(t *testing.T) {
	g := newGoogleClient(t)
	subject, email := uuid.NewString(), "new-"+g.email

	var wg sync.WaitGroup
	codes := make([]int, 5)
	for i := range codes {
		wg.Go(func() { codes[i] = g.google(subject, email).Code })
	}

	wg.Wait()

	for _, code := range codes {
		if code != 200 {
			t.Errorf("status codes %v", codes)
		}
	}

	linked := g.queryText(`SELECT count(*)::text FROM auth_identities WHERE provider_user_id = $1`, subject)
	if linked != "1" {
		t.Errorf("linked %s times", linked)
	}
}
