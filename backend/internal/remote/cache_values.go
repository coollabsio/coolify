package remote

import (
	"context"
	"errors"
	"time"

	"app/internal/phpserialize"
	"github.com/redis/go-redis/v9"
)

// GetValue reads a cache entry with an array. It returns nil for a missing key, and an error for a value with an object.
func (c RedisCache) GetValue(ctx context.Context, key string) (*phpserialize.Value, error) {
	raw, err := c.Values.Get(ctx, c.Prefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return phpserialize.FromCache(raw)
}

// PutValue stores scalars, slices, maps or a [phpserialize.Value] for PHP. A ttl of 0 keeps it forever.
func (c RedisCache) PutValue(ctx context.Context, key string, value any, ttl time.Duration) error {
	return c.Values.Set(ctx, c.Prefix+key, phpserialize.From(value).ForCache(), ttl).Err()
}

// AddValue is PutValue for a key that does not exist. It reports whether this call stored the value.
func (c RedisCache) AddValue(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	return set(ctx, c.Values, c.Prefix+key, phpserialize.From(value).ForCache(), ttl)
}

// Release is Cache::restoreLock($key, $owner)->release(). It frees the lock only when owner still holds it.
func (c RedisCache) Release(ctx context.Context, key, owner string) error {
	return releaseLock.Run(ctx, c.Locks, []string{c.Prefix + key}, owner).Err()
}
