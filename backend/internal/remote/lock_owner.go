package remote

import (
	"context"
	"time"
)

// LockAs takes Cache::lock($key, $ttl, $owner) for an owner that another process knows. release frees only this lock. A lock
// that is not released ends after ttl.
func (c RedisCache) LockAs(ctx context.Context, key, owner string, ttl time.Duration) (release func() error, ok bool, err error) {
	if ok, err = set(ctx, c.Locks, c.Prefix+key, owner, ttl); err != nil || !ok {
		return nil, false, err
	}
	return func() error { return releaseLock.Run(ctx, c.Locks, []string{c.Prefix + key}, owner).Err() }, true, nil
}
