package api

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/apipage"
	"app/internal/runtimestore"
)

// The PHP RedisStore stores numeric values directly. Keep each timer and
// counter separate so both implementations can consume the same window.
var hitWindow = runtimestore.NewScript(`
local count = tonumber(redis.call('GET', KEYS[1]) or 0)
local reset = tonumber(redis.call('GET', KEYS[2]))
local limit = tonumber(ARGV[1])
if not reset then
    count = 0
    reset = tonumber(ARGV[2]) + 60
    redis.call('SET', KEYS[2], reset, 'EX', 60)
    redis.call('SET', KEYS[1], 0, 'EX', 60)
elseif count >= limit then
    return {0, 0, reset}
end
count = redis.call('INCR', KEYS[1])
if count == 1 then redis.call('EXPIRE', KEYS[1], 60) end
return {1, math.max(0, limit - count), reset}
`, func(tx *runtimestore.Tx, keys, args []string) any {
	limit, reset := runtimestore.Number(args[0]), tx.Int(keys[1], 0)
	if reset == 0 {
		reset = runtimestore.Number(args[1]) + 60
		tx.Set(keys[1], reset, time.Minute)
		tx.Set(keys[0], 0, time.Minute)
	} else if tx.Int(keys[0], 0) >= limit {
		return []any{int64(0), int64(0), reset}
	}
	count := tx.Incr(keys[0])
	if count == 1 {
		tx.Expire(keys[0], time.Minute)
	}
	return []any{int64(1), max(0, limit-count), reset}
})

func (l *limits) sharedWindow(ctx context.Context, key string, limit int, now int64) (bool, int, int64, error) {
	// ThrottleRequests hashes the limiter name followed by the bare user ID or IP.
	_, identity, _ := strings.Cut(key, ":")
	base := l.Prefix + fmt.Sprintf("%x", md5.Sum([]byte("api"+identity)))
	result, err := hitWindow.Run(ctx, l.Client, []string{base, base + ":timer"}, limit, now).Int64Slice()
	if err != nil {
		return false, 0, 0, err
	}
	return result[0] == 1, int(result[1]), max(now, result[2]), nil
}

// A group of simultaneous denials may create only one block and notification.
var hitFailure = runtimestore.NewScript(`
local now = tonumber(ARGV[2])
if tonumber(redis.call('GET', KEYS[3]) or 0) > now then return 0 end
redis.call('SET', KEYS[2], now + 60, 'NX', 'EX', 60)
local count = redis.call('INCR', KEYS[1])
if count == 1 then redis.call('EXPIRE', KEYS[1], 60) end
if count < tonumber(ARGV[1]) then return 0 end
local strikes = redis.call('INCR', KEYS[4])
redis.call('EXPIRE', KEYS[4], 3600)
local seconds = ({60,300,900})[math.min(3, strikes)]
redis.call('SET', KEYS[3], now + seconds, 'EX', seconds)
redis.call('DEL', KEYS[1], KEYS[2])
return 1
`, func(tx *runtimestore.Tx, keys, args []string) any {
	now := runtimestore.Number(args[1])
	if tx.Int(keys[2], 0) > now {
		return int64(0)
	}
	if tx.Exists(keys[1]) == 0 {
		tx.Set(keys[1], now+60, time.Minute)
	}
	count := tx.Incr(keys[0])
	if count == 1 {
		tx.Expire(keys[0], time.Minute)
	}
	if count < runtimestore.Number(args[0]) {
		return int64(0)
	}
	strikes := tx.Incr(keys[3])
	tx.Expire(keys[3], time.Hour)
	seconds := []int64{60, 300, 900}[min(3, strikes)-1]
	tx.Set(keys[2], now+seconds, time.Duration(seconds)*time.Second)
	tx.Del(keys[0], keys[1])
	return int64(1)
})

func (l *limits) sharedFailure(ctx context.Context, key string, limit int, now int64) (bool, error) {
	base := l.Prefix + "api-failed-requests:" + key
	keys := []string{base, base + ":timer", base + ":blocked-until", base + ":strikes"}
	return hitFailure.Run(ctx, l.Client, keys, limit, now).Bool()
}

func redisUnavailable(w http.ResponseWriter) {
	apipage.Message(w, http.StatusServiceUnavailable, "Service unavailable.")
}
