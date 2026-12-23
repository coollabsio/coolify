package live

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"app/internal/handoff"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

// FromEnv connects with DATABASE_URL, COOLIFY_CACHE_URL, CACHE_PREFIX and the
// variables of handoff.FromEnv. It also reads COOLIFY_CLOUD, COOLIFY_VERSION
// and COOLIFY_ROOT, the directory of the PHP application.
func FromEnv() (*Deps, error) {
	queue, err := handoff.FromEnv()
	if err != nil {
		return nil, err
	}
	cache, err := redis.ParseURL(os.Getenv("COOLIFY_CACHE_URL"))
	if err != nil || os.Getenv("CACHE_PREFIX") == "" {
		return nil, errors.New("set COOLIFY_CACHE_URL and CACHE_PREFIX to the Laravel cache settings")
	}
	cfg, err := pgx.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil || os.Getenv("DATABASE_URL") == "" {
		return nil, errors.New("set DATABASE_URL to the PostgreSQL database")
	}
	cfg.RuntimeParams["timezone"] = "UTC"
	cfg.ConnectTimeout = 3 * time.Second
	d := &Deps{
		DB: openDB(cfg), Redis: redis.NewClient(cache), CachePrefix: os.Getenv("REDIS_PREFIX") + os.Getenv("CACHE_PREFIX"),
		Queue: queue, Key: queue.Key, Now: time.Now, Instance: Instance{Version: os.Getenv("COOLIFY_VERSION"), Root: os.Getenv("COOLIFY_ROOT")},
	}
	if d.Instance.Root == "" {
		d.Instance.Root = ".."
	}
	if raw := os.Getenv("COOLIFY_CLOUD"); raw != "" {
		if d.Instance.Cloud, err = strconv.ParseBool(raw); err != nil {
			return nil, errors.New("invalid COOLIFY_CLOUD")
		}
	}
	if d.Instance.Version == "" {
		var release struct{ Stable struct{ Coolify string } }
		data, err := os.ReadFile(filepath.Join(d.Instance.Root, "release.json"))
		if err != nil || json.Unmarshal(data, &release) != nil || release.Stable.Coolify == "" {
			return nil, errors.New("set COOLIFY_VERSION or COOLIFY_ROOT")
		}
		d.Instance.Version = release.Stable.Coolify
	}
	return d, nil
}

func openDB(cfg *pgx.ConnConfig) *sql.DB {
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(16)
	return db
}

// Close ends the connections after the worker stopped.
func (d *Deps) Close() {
	d.DB.Close()
	d.Redis.Close()
	d.Queue.Redis.Close()
}
