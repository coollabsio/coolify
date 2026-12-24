package webauth

import (
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// Attempt is RateLimiter::attempt(): it runs fn unless the limit is reached, and counts only a run without an error.
func (c *Context) Attempt(key string, limit, seconds int64, fn func() error) (allowed bool, err error) {
	full := c.App.CachePrefix + key
	count, err := c.App.Redis.Get(c, full).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		return false, err
	}
	if count >= limit {
		running, err := c.App.Redis.Exists(c, full+":timer").Result()
		if err != nil || running > 0 {
			return false, err
		}
		if err := c.App.Redis.Del(c, full).Err(); err != nil {
			return false, err
		}
	}
	if err := fn(); err != nil {
		return true, err
	}
	window := time.Duration(seconds) * time.Second
	if err := c.App.Redis.SetNX(c, full+":timer", c.App.Now().Unix()+seconds, window).Err(); err != nil {
		return true, err
	}
	count, err = c.App.Redis.Incr(c, full).Result()
	if err == nil && count == 1 {
		err = c.App.Redis.Expire(c, full, window).Err()
	}
	return true, err
}
