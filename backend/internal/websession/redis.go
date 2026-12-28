package websession

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/config"
	"app/internal/phpserialize"

	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

// LoginKey has the id of the signed-in user. The suffix is sha1("Illuminate\Auth\SessionGuard").
const LoginKey = "login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d"

// Redis has the sessions of the "redis" session driver. The value is the encrypted payload as a PHP-serialized string.
type Redis struct {
	Client *redis.Client
	// Prefix is REDIS_PREFIX followed by CACHE_PREFIX.
	Prefix string
}

// RedisFromEnv opens the Redis database of SESSION_CONNECTION. It returns nil when SESSION_DRIVER is not redis.
func RedisFromEnv() (*Redis, error) {
	s := config.Get()
	if s.Session.Driver != "redis" {
		return nil, nil
	}
	// PHP uses the "default" connection, which is the database of the queue, and not the one of the cache.
	variable, address := "COOLIFY_QUEUE_URL", s.QueueURL
	if s.Session.Connection == "cache" {
		variable, address = "COOLIFY_CACHE_URL", s.CacheURL
	}
	options, err := redis.ParseURL(address)
	if err != nil {
		return nil, errors.New(variable + " is not valid")
	}
	return &Redis{Client: redis.NewClient(options), Prefix: s.CachePrefix}, nil
}

func (r *Redis) read(ctx context.Context, e *crypt.Encrypter, id string) (*Value, bool, error) {
	stored, err := r.Client.Get(ctx, r.Prefix+id).Result()
	if errors.Is(err, redis.Nil) {
		return List(), false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read session: %w", err)
	}
	data, err := r.decode(e, stored)
	return data, true, err
}

func (r *Redis) decode(e *crypt.Encrypter, stored string) (*Value, error) {
	value, err := phpserialize.ParseInert(stored)
	if err != nil {
		return nil, ErrUnreadable
	}
	text, ok := value.Str()
	if !ok {
		return nil, ErrUnreadable
	}
	return open(e, text)
}

func (r *Redis) save(ctx context.Context, s *Session, payload string, lifetime time.Duration) error {
	_, err := r.Client.TxPipelined(ctx, func(p redis.Pipeliner) error {
		for _, id := range s.drop {
			p.Del(ctx, r.Prefix+id)
		}
		args := redis.SetArgs{TTL: lifetime}
		if s.exists {
			args.Mode = "XX" // A key that a logout deleted during the request stays deleted.
		}
		p.SetArgs(ctx, r.Prefix+s.id, phpserialize.Text(payload).Encode(), args)
		return nil
	})
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("write session: %w", err)
	}
	return nil
}

var globs = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

// DestroyUsers deletes all sessions of the users. Only the encrypted payload names the user, also in the sessions that
// PHP wrote, so this opens each session.
func (r *Redis) DestroyUsers(ctx context.Context, e *crypt.Encrypter, users ...int64) error {
	var cursor uint64
	for {
		keys, next, err := r.Client.Scan(ctx, cursor, globs.Replace(r.Prefix)+strings.Repeat("?", 40), 1000).Result()
		if err != nil {
			return fmt.Errorf("find sessions: %w", err)
		}
		if keys, err = r.ofUsers(ctx, e, keys, users); err != nil {
			return fmt.Errorf("find sessions: %w", err)
		}
		if len(keys) > 0 {
			if err := r.Client.Del(ctx, keys...).Err(); err != nil {
				return fmt.Errorf("delete sessions: %w", err)
			}
		}
		if cursor = next; cursor == 0 {
			return nil
		}
	}
}

// ofUsers keeps the keys with a session of the users. Other cache values can have a key of the same length.
func (r *Redis) ofUsers(ctx context.Context, e *crypt.Encrypter, keys []string, users []int64) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	values, err := r.Client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	var found []string
	for i, value := range values {
		stored, ok := value.(string)
		if !ok {
			continue
		}
		data, err := r.decode(e, stored)
		if err != nil {
			continue
		}
		if user, ok := integer(data.Get(LoginKey)); ok && slices.Contains(users, user) {
			found = append(found, keys[i])
		}
	}
	return found, nil
}

// EndRedisSessions signs users out if Redis stores the sessions.
func EndRedisSessions(ctx context.Context, key *crypt.Encrypter, users ...int64) error {
	store, err := RedisFromEnv()
	if err != nil || store == nil {
		return err
	}
	defer store.Client.Close()
	return store.DestroyUsers(ctx, key, users...)
}
