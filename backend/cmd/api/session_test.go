//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

const password = "correct-horse-battery"

// client calls the API as one registered user.
type client struct {
	t      *testing.T
	engine *gin.Engine
	pool   *pgxpool.Pool
	email  string
	ip     string // its own, so that tests do not share rate limits
}

func (c *client) newIP() {
	b := uuid.New()
	c.ip = netip.AddrFrom4([4]byte(b[:4])).String()
}

func newClient(t *testing.T) *client {
	t.Helper()
	c := &client{t: t, email: uuid.NewString() + "@example.com"}
	c.newIP()

	newAPI(t, &c.engine, &c.pool)
	c.expect(c.post("register", "", `{"email":"`+c.email+`","password":"`+password+`","fullName":"Budi"}`), 201, "")
	return c
}

func (c *client) post(operation, accessToken, body string) *httptest.ResponseRecorder {
	return c.send(http.MethodPost, "/v1/auth/"+operation, accessToken, body)
}

func (c *client) send(method, path, accessToken, body string) *httptest.ResponseRecorder {
	return c.sendKeyed(method, path, accessToken, body, "")
}

// sendKeyed adds an Idempotency-Key, unless it is empty.
func (c *client) sendKeyed(method, path, accessToken, body, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}

	req.RemoteAddr = c.ip + ":1234"
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}

	w := httptest.NewRecorder()
	c.engine.ServeHTTP(w, req)
	return w
}

func (c *client) login(email, password string) *httptest.ResponseRecorder {
	return c.post("login", "", `{"email":"`+email+`","password":"`+password+`","deviceName":"Pixel 9"}`)
}

func (c *client) refresh(token string) *httptest.ResponseRecorder {
	return c.post("refresh", "", `{"refreshToken":"`+token+`"}`)
}

func (c *client) expect(w *httptest.ResponseRecorder, status int, code string) {
	c.t.Helper()
	if w.Code != status || (code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`)) {
		c.t.Fatalf("got %d %s, want %d %s", w.Code, w.Body, status, code)
	}
}

func (c *client) tokens(w *httptest.ResponseRecorder) openapi.Tokens {
	c.t.Helper()
	c.expect(w, 200, "")

	var res openapi.TokensResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c *client) setStatus(status string) {
	c.t.Helper()
	_, err := c.pool.Exec(c.t.Context(), `UPDATE users SET status = $1 WHERE email = $2`, status, c.email)
	if err != nil {
		c.t.Fatal(err)
	}
}

func TestLogin(t *testing.T) {
	c := newClient(t)
	tokens := c.tokens(c.login(strings.ToUpper(c.email), password))
	if tokens.ExpiresIn != 900 {
		t.Errorf("expires in %d", tokens.ExpiresIn)
	}

	var (
		device string
		days   int
	)

	err := c.pool.QueryRow(t.Context(), `
		SELECT device_name, round(extract(epoch FROM expires_at - now()) / 86400)
		FROM sessions WHERE id = $1 AND strpos($2, refresh_token_hash) = 0`,
		strings.Split(tokens.RefreshToken, ".")[0], tokens.RefreshToken).Scan(&device, &days)
	if err != nil || device != "Pixel 9" || days != 30 {
		t.Errorf("device %q, %d days, %v", device, days, err)
	}

	wrong := c.login(c.email, "wrong-password")
	c.expect(wrong, 401, "INVALID_CREDENTIALS")
	unknown := c.login("nobody-"+c.email, password)
	c.expect(unknown, 401, "INVALID_CREDENTIALS")
	if detail(t, wrong) != detail(t, unknown) {
		t.Error("the response shows whether the account exists")
	}

	c.expect(c.login("not-an-email\\u0000", password), 401, "INVALID_CREDENTIALS")
	longName := `{"email":"a@b.co","password":"x","deviceName":"` + strings.Repeat("a", 101) + `"}`
	c.expect(c.post("login", "", longName), 422, "VALIDATION_ERROR")

	c.setStatus("suspended")
	c.expect(c.login(c.email, password), 403, "ACCOUNT_SUSPENDED")
	c.expect(c.login(c.email, "wrong-password"), 401, "INVALID_CREDENTIALS")
	c.expect(c.post("logout", tokens.AccessToken, ""), 403, "ACCOUNT_SUSPENDED")
	c.expect(c.refresh(tokens.RefreshToken), 403, "ACCOUNT_SUSPENDED")

	c.setStatus("deleted")
	c.expect(c.login(c.email, password), 401, "INVALID_CREDENTIALS")
	c.expect(c.refresh(tokens.RefreshToken), 401, "UNAUTHORIZED")
}

func detail(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var p openapi.Problem
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.Detail == nil {
		t.Fatalf("body %s: %v", w.Body, err)
	}

	return *p.Detail
}

func TestRefreshRotatesAndDetectsReuse(t *testing.T) {
	c := newClient(t)
	first := c.tokens(c.login(c.email, password))
	other := c.tokens(c.login(c.email, password))
	second := c.tokens(c.refresh(first.RefreshToken))
	third := c.tokens(c.refresh(second.RefreshToken))

	c.expect(c.refresh(first.RefreshToken), 401, "TOKEN_REUSED")
	c.expect(c.refresh(third.RefreshToken), 401, "UNAUTHORIZED")
	c.expect(c.post("logout", third.AccessToken, ""), 401, "UNAUTHORIZED")
	c.tokens(c.refresh(other.RefreshToken)) // another device stays signed in

	c.expect(c.refresh("nonsense"), 401, "UNAUTHORIZED")
	c.expect(c.refresh(uuid.NewString()+".secret"), 401, "UNAUTHORIZED")
}

func TestRefreshRefusesExpiredSession(t *testing.T) {
	c := newClient(t)
	tokens := c.tokens(c.login(c.email, password))
	if _, err := c.pool.Exec(t.Context(), `UPDATE sessions SET expires_at = now() WHERE id = $1`,
		strings.Split(tokens.RefreshToken, ".")[0]); err != nil {
		t.Fatal(err)
	}

	c.expect(c.refresh(tokens.RefreshToken), 401, "UNAUTHORIZED")
}

func TestConcurrentRefreshSucceedsOnce(t *testing.T) {
	c := newClient(t)
	tokens := c.tokens(c.login(c.email, password))
	codes := make([]int, 8)
	var wg sync.WaitGroup

	for i := range codes {
		wg.Go(func() { codes[i] = c.refresh(tokens.RefreshToken).Code })
	}

	wg.Wait()

	succeeded := 0
	for _, code := range codes {
		if code == 200 {
			succeeded++
		}
	}

	if succeeded != 1 {
		t.Errorf("status codes %v", codes)
	}
}

func TestLogout(t *testing.T) {
	c := newClient(t)
	tokens := c.tokens(c.login(c.email, password))
	c.expect(c.post("logout", "", ""), 401, "UNAUTHORIZED")
	c.expect(c.post("logout", "forged", ""), 401, "UNAUTHORIZED")
	c.expect(c.post("logout", tokens.AccessToken, ""), 204, "")
	c.expect(c.post("logout", tokens.AccessToken, ""), 401, "UNAUTHORIZED")
	c.expect(c.refresh(tokens.RefreshToken), 401, "UNAUTHORIZED")
}
