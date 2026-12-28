package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	cacheTTL     = time.Minute
	cacheTimeout = 500 * time.Millisecond
	versionKey   = "access:version"
)

// cache keeps each user's grants in Redis. Keys contain a version, so a new
// version clears every user at once. A request that read the database before a
// change stores its result under the old version, where nothing reads it.
type cache struct {
	redis *redis.Client
}

func newCache(rdb *redis.Client) *cache { return &cache{redis: rdb} }

// grants returns the cached grants or loads them. Without Redis it loads them
// every time (NFR-REL-6).
func (c *cache) grants(
	ctx context.Context,
	userID uuid.UUID,
	load func(context.Context, uuid.UUID) (grants, error),
) (grants, error) {
	key, cached, err := c.read(ctx, userID)
	if err != nil {
		slog.WarnContext(ctx, "permission cache unavailable", "error", err)
		return load(ctx, userID)
	}

	if cached != nil {
		return cached, nil
	}

	loaded, err := load(ctx, userID)
	if err != nil {
		return nil, err
	}

	if err := c.write(ctx, key, loaded); err != nil {
		slog.WarnContext(ctx, "permission cache not written", "error", err)
	}

	return loaded, nil
}

// read returns nil grants, and the key to store them under, on a miss.
func (c *cache) read(ctx context.Context, userID uuid.UUID) (string, grants, error) {
	ctx, cancel := context.WithTimeout(ctx, cacheTimeout)
	defer cancel()

	version, err := c.redis.Get(ctx, versionKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return "", nil, err
	}

	key := fmt.Sprintf("access:grants:%s:%s", version, userID)
	data, err := c.redis.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return key, nil, nil
	}
	if err != nil {
		return "", nil, err
	}

	var g grants
	if err := json.Unmarshal(data, &g); err != nil {
		return "", nil, err
	}

	return key, g, nil
}

func (c *cache) write(ctx context.Context, key string, g grants) error {
	ctx, cancel := context.WithTimeout(ctx, cacheTimeout)
	defer cancel()

	data, err := json.Marshal(g)
	if err != nil {
		return err
	}

	return c.redis.Set(ctx, key, data, cacheTTL).Err()
}

// clear makes a committed change apply on the next request (BR-ACC-9). The
// change is already saved, so a failure is logged; old grants then last at most
// cacheTTL.
func (c *cache) clear(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()

	if err := c.redis.Incr(ctx, versionKey).Err(); err != nil {
		slog.ErrorContext(ctx, "permission cache not cleared", "error", err)
	}
}
