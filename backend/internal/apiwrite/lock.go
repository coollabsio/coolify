package apiwrite

import (
	"context"
	"errors"
	"time"

	"app/internal/handoff"
	"app/internal/remote"
	"github.com/redis/go-redis/v9"
)

// ErrLockTimeout is Laravel's LockTimeoutException.
var ErrLockTimeout = errors.New("lock timeout")

// Cache is the Laravel cache, for locks and values that PHP also uses.
func (s *Service) Cache() (remote.Cache, error) {
	queue, _ := s.Queue.(*handoff.Queue)
	if queue == nil {
		return nil, errors.New("no queue")
	}
	locks, ok := queue.Redis.(*redis.Client)
	if !ok {
		return nil, errors.New("no lock connection")
	}
	return remote.RedisCache{Values: s.Effects.Redis, Locks: locks, Prefix: s.Effects.Prefix}, nil
}

// Block is Cache::lock($key, $ttl)->block($wait, $fn). It commits the work of fn
// before it releases the lock, so the next holder reads the new rows. An error
// of fn keeps only what fn committed itself. Rows written before the call are
// saved, so they stay unlocked during the wait.
func (u *Unit) Block(key string, ttl, wait time.Duration, fn func() error) error {
	cache, err := u.Cache()
	if err != nil {
		return err
	}
	if err := u.Commit(); err != nil {
		return err
	}
	deadline := time.Now().Add(wait)
	for {
		release, ok, err := cache.Lock(u.Ctx, key, ttl)
		if err != nil {
			return err
		}
		if ok {
			defer release()
			break
		}
		if !time.Now().Before(deadline) {
			return ErrLockTimeout
		}
		select {
		case <-time.After(250 * time.Millisecond):
		case <-u.Ctx.Done():
			return u.Ctx.Err()
		}
	}
	if err := fn(); err != nil {
		if failed := u.Restart(); failed != nil {
			return failed
		}
		return err
	}
	return u.Commit()
}

// Detach lets the request finish after the client disconnects, for changes at a
// provider that the database must record. It saves the rows written so far.
func (u *Unit) Detach() error {
	u.Ctx = context.WithoutCancel(u.Ctx)
	return u.Commit()
}
