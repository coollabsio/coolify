package main

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"strings"

	"github.com/redis/go-redis/v9"
)

// The PHP RedisStore stores numeric values directly. Keep each timer and
// counter separate so both implementations can consume the same window.
var hitWindow = redis.NewScript(`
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
`)

func (l *limits) sharedWindow(ctx context.Context, key string, limit int, now int64) (bool, int, int64, error) {
	// ThrottleRequests hashes the limiter name followed by the bare user ID or IP.
	_, identity, _ := strings.Cut(key, ":")
	base := l.prefix + fmt.Sprintf("%x", md5.Sum([]byte("api"+identity)))
	result, err := hitWindow.Run(ctx, l.client, []string{base, base + ":timer"}, limit, now).Int64Slice()
	if err != nil {
		return false, 0, 0, err
	}
	return result[0] == 1, int(result[1]), max(now, result[2]), nil
}

// A group of simultaneous denials may create only one block and notification.
var hitFailure = redis.NewScript(`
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
`)

func (l *limits) sharedFailure(ctx context.Context, key string, limit int, now int64) (bool, error) {
	base := l.prefix + "api-failed-requests:" + key
	keys := []string{base, base + ":timer", base + ":blocked-until", base + ":strikes"}
	return hitFailure.Run(ctx, l.client, keys, limit, now).Bool()
}

func redisUnavailable(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(http.StatusServiceUnavailable)
	fmt.Fprintln(w, `{"message":"Service unavailable."}`)
}
