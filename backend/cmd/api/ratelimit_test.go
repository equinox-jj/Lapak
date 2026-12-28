//go:build integration

package main

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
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

func TestAuthIsRefusedWithoutRedis(t *testing.T) {
	c := newClient(t)
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1/0")
	newAPI(t, &c.engine)
	c.expect(c.login(c.email, password), 503, "SERVICE_UNAVAILABLE")
}
