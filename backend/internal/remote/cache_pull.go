package remote

import (
	"context"
	"errors"

	"app/internal/phpserialize"
	"github.com/redis/go-redis/v9"
)

// PullValue is Cache::pull() for an array. Only one of two simultaneous calls gets the entry. It returns nil for a missing
// key, and an error for a value with an object.
func (c RedisCache) PullValue(ctx context.Context, key string) (*phpserialize.Value, error) {
	raw, err := c.Values.GetDel(ctx, c.Prefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return phpserialize.FromCache(raw)
}
