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
	"app/internal/handoff"
	"app/internal/latetx"
	"app/internal/outbound"
	"app/internal/remote"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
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
	cache, err := redis.ParseURL(settings.CacheURL)
	if err != nil {
		return nil, errors.New("set COOLIFY_CACHE_URL to the Laravel cache database")
	}
	sizeRedis(cache, pools)
	cfg, err := pgx.ParseConfig(settings.Database.URL)
	if err != nil || settings.Database.URL == "" {
		return nil, errors.New("set DATABASE_URL to the PostgreSQL database")
	}
	cfg.RuntimeParams["timezone"] = "UTC"
	cfg.ConnectTimeout = 3 * time.Second
	db, parts := openParts(cfg, connections)
	d := &Deps{
		DB: db, pools: parts, Redis: redis.NewClient(cache), CachePrefix: settings.CachePrefix,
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

func openDB(cfg *pgx.ConnConfig) *sql.DB { return stdlib.OpenDB(*cfg) }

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
func openParts(cfg *pgx.ConnConfig, connections int) (*sql.DB, []*sql.DB) {
	queries, transactions := openDB(cfg), openDB(cfg)
	single := max(1, connections*3/8)
	for db, limit := range map[*sql.DB]int{queries: single, transactions: connections - single} {
		db.SetMaxOpenConns(limit)
		// With fewer idle connections, parallel jobs open a new one for almost each query, which is slow.
		db.SetMaxIdleConns(limit)
		db.SetConnMaxIdleTime(time.Minute)
	}
	return latetx.Open(transactions, queries), []*sql.DB{transactions, queries}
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
