package remote

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cache holds the locks and marks that PHP and Go share through the Laravel cache.
type Cache interface {
	// Get returns "" and false for a missing key.
	Get(ctx context.Context, key string) (string, bool, error)
	// Put stores a value. A ttl of 0 keeps it forever.
	Put(ctx context.Context, key, value string, ttl time.Duration) error
	// Add stores a value only when the key is missing, and tells if it did.
	Add(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	Forget(ctx context.Context, key string) error
	// Lock tries once. Call release only when it returned true.
	Lock(ctx context.Context, key string, ttl time.Duration) (release func(), ok bool, err error)
}

// RedisCache uses the keys of Laravel's redis cache store, so its locks also exclude PHP.
type RedisCache struct {
	// Values is the `cache` connection, Locks the `default` connection (lock_connection of the store).
	Values, Locks *redis.Client
	// Prefix is REDIS_PREFIX followed by CACHE_PREFIX.
	Prefix string
}

// Get reads a Laravel cache value: a plain number, or a serialized string or boolean.
func (c RedisCache) Get(ctx context.Context, key string) (string, bool, error) {
	value, err := c.Values.Get(ctx, c.Prefix+key).Result()
	if errors.Is(err, redis.Nil) || value == "N;" {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if rest, ok := strings.CutPrefix(value, "s:"); ok {
		if _, text, found := strings.Cut(rest, `:"`); found {
			value = strings.TrimSuffix(text, `";`)
		}
	} else if rest, ok := strings.CutPrefix(value, "b:"); ok {
		value = strings.TrimSuffix(rest, ";")
	}
	return value, true, nil
}

// laravelValue keeps numbers plain, as RedisStore does. PHP must be able to read the scan error, so
// other text is written as a serialized string. Nothing else is ever serialized.
func laravelValue(value string) string {
	if _, err := strconv.Atoi(value); err == nil {
		return value
	}
	return "s:" + strconv.Itoa(len(value)) + `:"` + value + `";`
}

func (c RedisCache) Put(ctx context.Context, key, value string, ttl time.Duration) error {
	return c.Values.Set(ctx, c.Prefix+key, laravelValue(value), ttl).Err()
}

func (c RedisCache) Add(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return set(ctx, c.Values, c.Prefix+key, laravelValue(value), ttl)
}

func set(ctx context.Context, client *redis.Client, key, value string, ttl time.Duration) (bool, error) {
	err := client.SetArgs(ctx, key, value, redis.SetArgs{Mode: "NX", TTL: ttl}).Err()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return err == nil, err
}

func (c RedisCache) Forget(ctx context.Context, key string) error {
	return c.Values.Del(ctx, c.Prefix+key).Err()
}

var releaseLock = redis.NewScript(`if redis.call('get', KEYS[1]) == ARGV[1] then return redis.call('del', KEYS[1]) else return 0 end`)

func (c RedisCache) Lock(ctx context.Context, key string, ttl time.Duration) (func(), bool, error) {
	owner := rand.Text()
	ok, err := set(ctx, c.Locks, c.Prefix+key, owner, ttl)
	if err != nil || !ok {
		return nil, false, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = releaseLock.Run(ctx, c.Locks, []string{c.Prefix + key}, owner).Err()
	}, true, nil
}

// MemoryCache serves one process. Use it only where no PHP process shares the SSH directory, as in tests.
type MemoryCache struct {
	mu     sync.Mutex
	values map[string]memoryValue
}

type memoryValue struct {
	text    string
	expires time.Time
}

func NewMemoryCache() *MemoryCache { return &MemoryCache{values: map[string]memoryValue{}} }

func (c *MemoryCache) live(key string) (string, bool) {
	value, ok := c.values[key]
	if ok && !value.expires.IsZero() && time.Now().After(value.expires) {
		delete(c.values, key)
		return "", false
	}
	return value.text, ok
}

func (c *MemoryCache) store(key, value string, ttl time.Duration) {
	entry := memoryValue{text: value}
	if ttl > 0 {
		entry.expires = time.Now().Add(ttl)
	}
	c.values[key] = entry
}

func (c *MemoryCache) Get(_ context.Context, key string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, ok := c.live(key)
	return value, ok, nil
}

func (c *MemoryCache) Put(_ context.Context, key, value string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store(key, value, ttl)
	return nil
}

func (c *MemoryCache) Add(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.live(key); ok {
		return false, nil
	}
	c.store(key, value, ttl)
	return true, nil
}

func (c *MemoryCache) Forget(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.values, key)
	return nil
}

func (c *MemoryCache) Lock(ctx context.Context, key string, ttl time.Duration) (func(), bool, error) {
	owner := rand.Text()
	ok, err := c.Add(ctx, "lock:"+key, owner, ttl)
	if !ok || err != nil {
		return nil, false, err
	}
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if value, ok := c.live("lock:" + key); ok && value == owner {
			delete(c.values, "lock:"+key)
		}
	}, true, nil
}

var errLockTimeout = errors.New("lock timeout")

// block waits for a lock like Lock::block() of Laravel, which tries every 250 ms.
func block(ctx context.Context, cache Cache, key string, ttl, wait time.Duration, run func() error) error {
	deadline := time.Now().Add(wait)
	for {
		release, ok, err := cache.Lock(ctx, key, ttl)
		if err != nil {
			return err
		}
		if ok {
			defer release()
			return run()
		}
		if !time.Now().Before(deadline) {
			return errLockTimeout
		}
		if err := sleep(ctx, 250*time.Millisecond); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func hostname() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "unknown"
	}
	return name
}
