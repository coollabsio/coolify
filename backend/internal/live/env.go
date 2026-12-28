package live

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log"
	"runtime"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/runtimestore"
	"github.com/redis/go-redis/v9"
)

// FromEnv connects to the database and the Redis databases of config.Get.
func FromEnv() (*Deps, error) {
	settings := config.Get()
	if err := settings.Err("worker"); err != nil {
		return nil, err
	}
	if settings.Version == "" {
		return nil, errors.New("set COOLIFY_VERSION or COOLIFY_ROOT")
	}
	pools, err := PoolsFromEnv(settings.Cloud)
	if err != nil {
		return nil, err
	}
	connections, err := databaseConnections(settings.Cloud)
	if err != nil {
		return nil, err
	}
	queue, err := handoff.FromEnvWith(func(o *redis.Options) { sizeRedis(o, pools) })
	if err != nil {
		return nil, err
	}
	cache, err := runtimestore.Open(settings.CacheURL, func(o *redis.Options) { sizeRedis(o, pools) })
	if err != nil {
		return nil, errors.New("set COOLIFY_CACHE_URL to the Laravel cache database")
	}
	db, parts, err := openParts(settings.Database.URL, connections)
	if err != nil {
		return nil, err
	}
	d := &Deps{
		DB: db, pools: parts, Redis: cache, CachePrefix: settings.CachePrefix,
		Queue: queue, Key: queue.Key, Now: time.Now, Instance: Instance{Version: settings.Version, Root: settings.Paths.Root, Cloud: settings.Cloud},
	}
	if raw := settings.Testing.Now; raw != "" && (settings.App.Env == "testing" || settings.Local()) {
		now, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, errors.New("invalid COOLIFY_TEST_NOW")
		}
		d.Now = func() time.Time { return now }
	}
	d.Remote = remote.New(remote.Options{
		DB: d.DB, Key: d.Key, Now: d.Now,
		Cache: remote.RedisCache{Values: d.Redis, Locks: queue.Redis.(*redis.Client), Prefix: d.CachePrefix},
		OnHostKeyMismatch: func(ctx context.Context, id int64) {
			if queue.Push(ctx, handoff.Job{Class: `App\Jobs\ServerConnectionCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}}) != nil {
				log.Printf("live: cannot queue the connection check of server %d", id)
			}
		},
	})
	d.HTTP = outbound.New(d.DB, d.Instance.Cloud)
	d.Write = &apiwrite.Service{
		DB: d.DB, Effects: &access.Effects{Writer: d.DB, Redis: d.Redis, Prefix: d.CachePrefix},
		Crypt: d.Key, Queue: queue, Remote: d.Remote, HTTP: d.HTTP, Cloud: d.Instance.Cloud, Clock: d.Now,
	}
	return d, nil
}

// databaseConnections is the PostgreSQL limit of this process. Most slots wait for SSH and hold no connection, so Cloud
// needs far fewer connections than slots.
func databaseConnections(cloud bool) (int, error) {
	fallback := 16
	if cloud {
		fallback = 64
	}
	settings := config.Get()
	if err := settings.Err("worker"); err != nil {
		return 0, err
	}
	n := cmp.Or(settings.Worker.DBConnections, fallback)
	if n < 2 {
		return 0, errors.New("WORKER_DB_CONNECTIONS must be at least 2: one for transactions and one for single queries")
	}
	return n, nil
}

// openParts divides the connections between transactions and single queries. A job with an open transaction also sends
// single queries, so with one part, many such jobs would wait for each other forever. latetx also takes a connection only
// at the first statement of a transaction. Without it, a unit of work keeps one during its SSH commands.
func openParts(address string, connections int) (*sql.DB, []*sql.DB, error) {
	single := max(1, connections*3/8)
	utc := map[string]string{"timezone": "UTC"}
	transactions, err := database.Open(address, database.Options{Connections: connections - single, Settings: utc})
	if err != nil {
		return nil, nil, err
	}
	queries, err := database.Open(address, database.Options{Connections: single, Settings: utc})
	if err != nil {
		transactions.Close()
		return nil, nil, err
	}
	return database.Late(address, transactions, queries), []*sql.DB{transactions, queries}, nil
}

// sizeRedis lets each slot use a connection at the same time as the loops of the pools, which wait in BLPOP. The default
// is 10 for each CPU, and a command fails after four seconds without a free connection. Redis opens only what is in use.
func sizeRedis(o *redis.Options, pools []Pool) {
	const others = 16 // The loops of the inbox and the pools, the report and the scheduler.
	need := others
	for _, pool := range pools {
		need += max(pool.Slots, MaxSlots) // SetSlots can add slots later.
	}
	o.PoolSize = max(o.PoolSize, need, 10*runtime.GOMAXPROCS(0))
}

// Close ends the connections after the worker stopped.
func (d *Deps) Close() {
	d.DB.Close()
	for _, pool := range d.pools {
		pool.Close()
	}
	d.Redis.Close()
	d.Queue.Redis.Close()
}
