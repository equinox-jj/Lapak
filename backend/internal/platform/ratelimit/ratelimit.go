// Package ratelimit counts requests in Redis.
package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

const (
	redisTimeout = 2 * time.Second

	// failOpenTimeout is shorter, because every request waits for it when Redis hangs.
	failOpenTimeout = 500 * time.Millisecond
)

var Module = fx.Module("ratelimit", fx.Provide(New))

type Limiter struct {
	redis *redis.Client
}

func New(rdb *redis.Client) *Limiter { return &Limiter{redis: rdb} }

// Rule allows Max requests in a window that opens with the first one.
type Rule struct {
	Name   string
	Max    int64
	Window time.Duration

	// FailOpen allows requests while Redis cannot be reached, instead of refusing
	// them.
	FailOpen bool
}

// hit counts a request and returns the count and the milliseconds left. It is a
// script so that a counter can never be left without an expiry.
var hit = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return {count, redis.call('PTTL', KEYS[1])}
`)

// Allow counts a request by the client that identity describes, such as an IP
// and an email. It returns RATE_LIMITED over the limit. When Redis cannot be
// reached it returns SERVICE_UNAVAILABLE, unless the rule fails open (NFR-REL-6).
func (l *Limiter) Allow(ctx context.Context, rule Rule, identity ...string) error {
	timeout := redisTimeout
	if rule.FailOpen {
		timeout = failOpenTimeout
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	result, err := hit.Run(ctx, l.redis, []string{key(rule, identity)}, rule.Window.Milliseconds()).Int64Slice()
	if err == nil && len(result) != 2 {
		err = fmt.Errorf("unexpected reply %v", result)
	}
	if err != nil {
		slog.ErrorContext(ctx, "rate limit check failed", "rule", rule.Name, "error", err)
		if rule.FailOpen {
			return nil
		}

		return apperr.New("SERVICE_UNAVAILABLE", "Try again in a moment.")
	}

	if count, left := result[0], result[1]; count > rule.Max {
		return &apperr.Error{
			Code:       "RATE_LIMITED",
			Detail:     "Too many tries. Wait a moment.",
			RetryAfter: time.Duration(left) * time.Millisecond,
		}
	}

	return nil
}

// key hashes the identity to keep personal data out of Redis.
func key(rule Rule, identity []string) string {
	sum := sha256.Sum256([]byte(strings.Join(identity, "\n")))
	return "ratelimit:" + rule.Name + ":" + hex.EncodeToString(sum[:])
}
