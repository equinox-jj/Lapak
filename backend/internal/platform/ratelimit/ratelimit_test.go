//go:build integration

package ratelimit

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

func TestAllow(t *testing.T) {
	opts, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}

	client := redis.NewClient(opts)
	t.Cleanup(func() { _ = client.Close() })

	l := New(client)
	rule := Rule{Name: "test", Max: 2, Window: time.Second}
	a, b := uuid.NewString(), uuid.NewString()

	allowed := func(identity ...string) {
		t.Helper()
		if err := l.Allow(t.Context(), rule, identity...); err != nil {
			t.Fatal(err)
		}
	}

	allowed(a, "x")
	allowed(a, "x")

	var e *apperr.Error
	if err := l.Allow(t.Context(), rule, a, "x"); !errors.As(err, &e) || e.Code != "RATE_LIMITED" ||
		e.RetryAfter <= 0 || e.RetryAfter > rule.Window {
		t.Fatalf("got %+v", err)
	}

	allowed(a, "y") // each part of the identity counts
	allowed(b, "x")
	time.Sleep(e.RetryAfter + 50*time.Millisecond)
	allowed(a, "x")
}
