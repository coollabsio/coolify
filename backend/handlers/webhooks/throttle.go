package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/runtimestore"
	"app/models"
	"github.com/redis/go-redis/v9"
)

const (
	maxFailures   = 30
	failureWindow = 60 * time.Second
	// ManualWebhookSecret::UNTHROTTLED_MIN_LENGTH. Nobody can guess a longer secret.
	unthrottledLength = 32
)

// failureKey is manualWebhookFailureKey(): the failure counter that Go and PHP
// share for an application, or "" for a long secret.
func (d *delivery) failureKey(provider string, app *models.Application, secret string) string {
	if utf8.RuneCountInString(secret) >= unthrottledLength {
		return ""
	}
	// X-Forwarded-For does not count: a client can change it for each guess.
	address, _, err := net.SplitHostPort(d.R.RemoteAddr)
	if err != nil {
		address = d.R.RemoteAddr
	}
	if d.Cloud {
		if header := d.R.Header.Get("CF-Connecting-IP"); header != "" {
			if ip, err := netip.ParseAddr(header); err == nil && ip.Zone() == "" {
				address = header
			}
		}
	}
	return "manual-webhook-failures:" + provider + ":" + address + ":" + app.UUID
}

// locked is hasTooManyManualWebhookFailures().
func (d *delivery) locked(key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	n, err := d.redisInt(key)
	if err != nil || n < maxFailures {
		return false, err
	}
	timer, err := d.Effects.Redis.Exists(d.Ctx, d.Effects.Prefix+key+":timer").Result()
	if err == nil && timer == 0 {
		err = d.Effects.Redis.Del(d.Ctx, d.Effects.Prefix+key).Err()
	}
	return timer > 0, err
}

func (d *delivery) redisInt(key string) (int64, error) {
	text, err := d.Effects.Redis.Get(d.Ctx, d.Effects.Prefix+key).Result()
	if err == redis.Nil {
		err = nil
	}
	return apiwrite.Int(text), err
}

// hit is RateLimiter::hit(). Laravel stores numbers without serialization.
var hit = runtimestore.NewScript(`
redis.call('SET', KEYS[2], ARGV[1], 'NX', 'EX', ARGV[2])
local added = redis.call('SET', KEYS[1], 0, 'NX', 'EX', ARGV[2])
local hits = redis.call('INCR', KEYS[1])
if not added and hits == 1 then redis.call('SET', KEYS[1], 1, 'EX', ARGV[2]) end
return hits`, func(tx *runtimestore.Tx, keys, args []string) any {
	window := runtimestore.Seconds(args[1])
	if tx.Exists(keys[1]) == 0 {
		tx.Set(keys[1], args[0], window)
	}
	if tx.Exists(keys[0]) == 0 {
		tx.Set(keys[0], 0, window)
	}
	return tx.Incr(keys[0])
})

var seenMarker = regexp.MustCompile(`"([0-9a-f]{64})"`)

// recordFailure is recordManualWebhookFailure(). The same guess counts once in
// each window.
func (d *delivery) recordFailure(key, attempt string) error {
	prefix, cache := d.Effects.Prefix, d.Effects.Redis
	marker := sign([]byte("manual-webhook-failure:"+attempt), config.Get().App.Key)
	attempts, err := d.redisInt(key)
	if err != nil {
		return err
	}
	seen := []string{}
	if attempts > 0 {
		stored, err := cache.Get(d.Ctx, prefix+key+":seen").Result()
		if err != nil && err != redis.Nil {
			return err
		}
		for _, match := range seenMarker.FindAllStringSubmatch(stored, -1) {
			seen = append(seen, match[1])
		}
	}
	if slices.Contains(seen, marker) {
		return nil
	}
	if err := hit.Run(d.Ctx, cache, []string{prefix + key, prefix + key + ":timer"}, d.Now().Unix()+60, 60).Err(); err != nil {
		return err
	}
	if len(seen) >= maxFailures {
		return nil
	}
	return cache.Set(d.Ctx, prefix+key+":seen", phpList(append(seen, marker)), failureWindow).Err()
}

// phpList is serialize() of a list of strings, the form of Laravel's cache.
func phpList(list []string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "a:%d:{", len(list))
	for i, item := range list {
		fmt.Fprintf(&out, `i:%d;s:%d:"%s";`, i, len(item), item)
	}
	return out.String() + "}"
}

// sign is hash_hmac('sha256', $body, $secret).
func sign(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// equal is hash_equals().
func equal(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }

// attempt is manualWebhookSignedPayloadAttempt().
func (d *delivery) attempt(signature string) string {
	return fmt.Sprintf("hmac:%x:%s", sha256.Sum256(d.body), signature)
}
