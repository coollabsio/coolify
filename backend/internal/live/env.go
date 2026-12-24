package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/latetx"
	"app/internal/outbound"
	"app/internal/remote"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

// FromEnv connects with DATABASE_URL, COOLIFY_CACHE_URL, CACHE_PREFIX and the
// variables of handoff.FromEnv. It also reads COOLIFY_CLOUD, COOLIFY_VERSION
// and COOLIFY_ROOT, the directory of the PHP application, and the variables of
// PoolsFromEnv and databaseConnections.
func FromEnv() (*Deps, error) {
	var cloud bool
	var err error
	if raw := os.Getenv("COOLIFY_CLOUD"); raw != "" {
		if cloud, err = strconv.ParseBool(raw); err != nil {
			return nil, errors.New("invalid COOLIFY_CLOUD")
		}
	}
	pools, err := PoolsFromEnv(cloud)
	if err != nil {
		return nil, err
	}
	connections, err := databaseConnections(cloud)
	if err != nil {
		return nil, err
	}
	queue, err := handoff.FromEnvWith(func(o *redis.Options) { sizeRedis(o, pools) })
	if err != nil {
		return nil, err
	}
	cache, err := redis.ParseURL(os.Getenv("COOLIFY_CACHE_URL"))
	if err != nil || os.Getenv("CACHE_PREFIX") == "" {
		return nil, errors.New("set COOLIFY_CACHE_URL and CACHE_PREFIX to the Laravel cache settings")
	}
	sizeRedis(cache, pools)
	cfg, err := pgx.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil || os.Getenv("DATABASE_URL") == "" {
		return nil, errors.New("set DATABASE_URL to the PostgreSQL database")
	}
	cfg.RuntimeParams["timezone"] = "UTC"
	cfg.ConnectTimeout = 3 * time.Second
	db, parts := openParts(cfg, connections, cloud)
	d := &Deps{
		DB: db, pools: parts, Redis: redis.NewClient(cache), CachePrefix: os.Getenv("REDIS_PREFIX") + os.Getenv("CACHE_PREFIX"),
		Queue: queue, Key: queue.Key, Now: time.Now, Instance: Instance{Version: os.Getenv("COOLIFY_VERSION"), Root: os.Getenv("COOLIFY_ROOT"), Cloud: cloud},
	}
	if raw := os.Getenv("COOLIFY_TEST_NOW"); raw != "" && os.Getenv("APP_ENV") == "testing" {
		now, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, errors.New("invalid COOLIFY_TEST_NOW")
		}
		d.Now = func() time.Time { return now }
	}
	if d.Instance.Root == "" {
		d.Instance.Root = ".."
	}
	if d.Instance.Version == "" {
		var release struct{ Stable struct{ Coolify string } }
		data, err := os.ReadFile(filepath.Join(d.Instance.Root, "release.json"))
		if err != nil || json.Unmarshal(data, &release) != nil || release.Stable.Coolify == "" {
			return nil, errors.New("set COOLIFY_VERSION or COOLIFY_ROOT")
		}
		d.Instance.Version = release.Stable.Coolify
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
	n, err := Positive("COOLIFY_GO_WORKER_DB_CONNECTIONS", fallback)
	if err == nil && n < 2 {
		err = errors.New("COOLIFY_GO_WORKER_DB_CONNECTIONS must be at least 2: one for transactions and one for single queries")
	}
	return n, err
}

// openParts divides the connections between transactions and single queries. A job with an open transaction also sends
// single queries, so with one part, many such jobs would wait for each other forever. latetx also takes a connection only
// at the first statement of a transaction. Without it, a unit of work keeps one during its SSH commands.
func openParts(cfg *pgx.ConnConfig, connections int, cloud bool) (*sql.DB, []*sql.DB) {
	queries, transactions := openDB(cfg), openDB(cfg)
	single := max(1, connections*3/8)
	for db, limit := range map[*sql.DB]int{queries: single, transactions: connections - single} {
		db.SetMaxOpenConns(limit)
		// Two idle connections in total, as many as one pool keeps by default. Cloud keeps more, because opening one for
		// almost each query is slow.
		db.SetMaxIdleConns(1)
		if cloud {
			db.SetMaxIdleConns(limit)
			db.SetConnMaxIdleTime(time.Minute)
		}
	}
	return latetx.Open(transactions, queries), []*sql.DB{transactions, queries}
}

// sizeRedis lets each slot use a connection at the same time as the loops of the pools, which wait in BLPOP. The default
// is 10 for each CPU, and a command fails after four seconds without a free connection. Redis opens only what is in use.
func sizeRedis(o *redis.Options, pools []Pool) {
	const others = 16 // The loops of the inbox and the pools, the report and the scheduler.
	need := others
	for _, pool := range pools {
		need += pool.Slots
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
