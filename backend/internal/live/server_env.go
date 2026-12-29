package live

import (
	"app/internal/remote"
	"app/internal/serverstate"

	"github.com/redis/go-redis/v9"
)

// Cache is Laravel's cache store. Its locks are on the queue connection, see lock_connection in config/cache.php.
func (d *Deps) Cache() remote.RedisCache {
	locks, _ := d.Queue.Redis.(*redis.Client)
	return remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix}
}

// ServerEnv is what the operations on a server need.
func (d *Deps) ServerEnv() *serverstate.Env {
	return &serverstate.Env{
		DB: d.DB, Cache: d.Cache(), Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud,
		Version: d.Instance.Version, Root: d.Instance.Root, Storage: remote.ConfigFromEnv().StorageDir,
	}
}
