package webauth

import (
	"app/internal/runtimestore"
)

// undoAttempt returns the count of an Attempt that failed in fn.
var undoAttempt = runtimestore.NewScript(`
local count = tonumber(redis.call('GET', KEYS[1]) or 0)
if count <= 1 then
    redis.call('DEL', KEYS[1], KEYS[2])
    return 0
end
redis.call('DECR', KEYS[1])
return count - 1
`, func(tx *runtimestore.Tx, keys, _ []string) any {
	count := tx.Int(keys[0], 0)
	if count <= 1 {
		tx.Del(keys[0], keys[1])
		return int64(0)
	}
	return tx.Decr(keys[0])
})

// Attempt is RateLimiter::attempt(): it runs fn unless the limit is reached, and counts only a run without an error.
// It counts the attempt before fn in one atomic step, so parallel requests cannot pass the limit.
func (c *Context) Attempt(key string, limit, seconds int64, fn func() error) (allowed bool, err error) {
	full := c.App.CachePrefix + key
	now := c.App.Now().Unix()
	result, err := hit.Run(c, c.App.Redis, []string{full, full + ":timer"}, limit, now, seconds).Int64Slice()
	if err != nil {
		return false, err
	}
	if result[0] != 1 {
		return false, nil
	}
	if err := fn(); err != nil {
		// Keep the error of fn; an over-count when the undo fails is safe.
		_ = undoAttempt.Run(c, c.App.Redis, []string{full, full + ":timer"}).Err()
		return true, err
	}
	return true, nil
}
