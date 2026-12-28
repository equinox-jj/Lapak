// Package redis provides the Redis client.
package redis

import (
	"context"
	"fmt"

	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

var Module = fx.Module("redis", fx.Provide(newClient))

// newClient does not ping: reads must keep working while Redis is down
// (NFR-REL-6). /readyz reports the outage.
func newClient(lc fx.Lifecycle, cfg config.Config) (*goredis.Client, error) {
	opts, err := goredis.ParseURL(cfg.RedisURL)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}

	client := goredis.NewClient(opts)
	lc.Append(fx.Hook{OnStop: func(context.Context) error { return client.Close() }})
	return client, nil
}
