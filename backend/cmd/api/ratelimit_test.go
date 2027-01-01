//go:build integration

package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestAuthRateLimits(t *testing.T) {
	c := newClient(t)

	for name, send := range map[string]func(email string) *httptest.ResponseRecorder{
		"login": func(email string) *httptest.ResponseRecorder {
			return c.login(email, "wrong-password")
		},
		"forgot-password": func(email string) *httptest.ResponseRecorder {
			return c.post("forgot-password", "", `{"email":"`+email+`"}`)
		},
		"register": func(email string) *httptest.ResponseRecorder {
			return c.post("register", "", `{"email":"`+email+`"}`)
		},
		"reset-password": func(string) *httptest.ResponseRecorder {
			return c.reset("nope", newPassword)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c.t = t
			c.newIP()

			for range 5 {
				if w := send(c.email); w.Code == 429 {
					t.Fatal("limited too early")
				}
			}

			w := send(" " + strings.ToUpper(c.email)) // the same account
			c.expect(w, 429, "RATE_LIMITED")
			if s, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || s < 1 || s > 60 {
				t.Errorf("Retry-After %q", w.Header().Get("Retry-After"))
			}

			if name != "reset-password" {
				if w := send("other-" + c.email); w.Code == 429 {
					t.Error("another email is limited too")
				}
			}

			c.newIP()
			if w := send(c.email); w.Code == 429 {
				t.Error("another IP is limited too")
			}
		})
	}
}

func TestAuthLimitOfOneNetwork(t *testing.T) {
	t.Setenv("RATE_LIMITS", "on")
	c := newClient(t)
	c.newIP()

	// Another email each time. The operations share the limit.
	for i := range 30 {
		email := uuid.NewString() + "@example.com"
		operation, body := "login", `{"email":"`+email+`","password":"wrong-password"}`
		if i%2 == 1 {
			operation, body = "forgot-password", `{"email":"`+email+`"}`
		}

		if w := c.post(operation, "", body); w.Code == 429 {
			t.Fatalf("limited after %d requests", i)
		}
	}

	c.expect(c.login(c.email, password), 429, "RATE_LIMITED")
	c.newIP()
	c.expect(c.login(c.email, password), 200, "")
}

func TestAuthLimitOfOneAccount(t *testing.T) {
	c := newClient(t)
	for range 20 {
		c.newIP()
		for range 5 {
			c.expect(c.login(c.email, "wrong-password"), 401, "INVALID_CREDENTIALS")
		}
	}

	c.newIP()
	c.expect(c.login(c.email, password), 429, "RATE_LIMITED")
	c.expect(c.post("forgot-password", "", `{"email":"`+c.email+`"}`), 204, "")
}

func TestAuthIsRefusedWithoutRedis(t *testing.T) {
	c := newClient(t)
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1/0")
	newAPI(t, &c.engine)
	c.expect(c.login(c.email, password), 503, "SERVICE_UNAVAILABLE")
}

func TestRequestRateLimits(t *testing.T) {
	t.Setenv("RATE_LIMITS", "on")

	const order = "/v1/checkouts"
	s := newShopper(t)
	other := newShopper(t)
	agentToken := s.agentToken(`"catalog:read"`).Secret

	// use sends requests that must pass, and then one that must not.
	use := func(limit int, send func() *httptest.ResponseRecorder) {
		t.Helper()
		for i := range limit {
			if w := send(); w.Code == 429 {
				t.Fatalf("limited after %d requests", i)
			}
		}

		w := send()
		s.expect(w, 429, "RATE_LIMITED")
		if seconds, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 60 {
			t.Errorf("Retry-After %q", w.Header().Get("Retry-After"))
		}
	}

	get := func(token string) *httptest.ResponseRecorder {
		return s.send(http.MethodGet, "/v1/categories", token, "")
	}

	post := func(s shopper, path string) *httptest.ResponseRecorder {
		return s.sendKeyed(http.MethodPost, path, s.token, "{}", uuid.NewString())
	}

	// Ordering, confirming and paying share a limit, whatever the answer is.
	paths := []string{order, order + "/" + uuid.NewString() + "/confirm", order + "/" + uuid.NewString() + "/pay"}
	sent := 0
	use(10, func() *httptest.ResponseRecorder {
		sent++
		return post(s, paths[sent%len(paths)])
	})
	s.newIP() // a user cannot escape by changing networks
	s.expect(post(s, order), 429, "RATE_LIMITED")
	if w := post(other, order); w.Code == 429 {
		t.Error("another user is limited too")
	}

	// Guests share a limit per network, for reads and their cart.
	use(60, func() *httptest.ResponseRecorder { return get("") })
	s.expect(s.guestShopper().call("GET", "", ""), 429, "RATE_LIMITED")
	s.expect(s.send(http.MethodGet, "/healthz", "", ""), 200, "")
	if w := s.send(http.MethodPost, "/v1/webhooks/payments/sandbox", "", "{}"); w.Code == 429 {
		t.Error("webhooks are limited")
	}

	// Users are not held back by the guests of their network. Making the agent token
	// was the first of their requests, and the assistant counts as the user.
	s.expect(s.send(http.MethodGet, "/v1/me", s.token, ""), 200, "")
	use(118, func() *httptest.ResponseRecorder {
		return s.send(http.MethodGet, "/v1/products?limit=1", agentToken, "")
	})
	s.expect(s.send(http.MethodGet, "/v1/me", s.token, ""), 429, "RATE_LIMITED")

	s.newIP()
	s.expect(get(""), 200, "")
}

func TestRequestsWorkWithoutRedis(t *testing.T) {
	t.Setenv("RATE_LIMITS", "on")
	s := newShopper(t)
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1/0")
	newAPI(t, &s.engine)
	s.expect(s.send(http.MethodGet, "/v1/categories", "", ""), 200, "")
	s.expect(s.send(http.MethodGet, "/v1/me", s.token, ""), 200, "")
}

func TestRateLimitsOff(t *testing.T) {
	t.Setenv("RATE_LIMITS", "off")
	c := newClient(t)
	for range publicLimit.Max + 1 {
		c.expect(c.send(http.MethodGet, "/v1/banners", "", ""), 200, "")
	}
}
