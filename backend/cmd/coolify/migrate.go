package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/schema"
	"github.com/redis/go-redis/v9"
)

func init() {
	register("migrate", "Create the database schema, or upgrade the database of an older release", migrate)
	register("start:migration", "The same as migrate", migrate)
}

// migrateOptions are the options of php artisan migrate that Go accepts. It always waits for another run, asks nothing,
// and cannot roll back, so they change nothing.
var migrateOptions = []string{"--force", "--isolated", "--step", "--graceful", "--no-interaction", "-n", "--ansi", "--no-ansi"}

func migrate(ctx context.Context, args []string) error {
	for _, arg := range args {
		if !slices.Contains(migrateOptions, arg) {
			return fmt.Errorf("migrate does not accept %q", arg)
		}
	}
	if err := config.Load(); err != nil {
		return err
	}
	s := config.Get()
	if !s.Migrate {
		fmt.Println("Migration is disabled on this server.")
		return nil
	}
	pool, run, err := migrator(s.Database.URL)
	if err != nil {
		return errors.New("the database settings are not valid")
	}
	defer pool.Close()
	queue, err := handoff.FromEnv()
	if err != nil {
		return err
	}
	defer queue.Redis.Close()
	cache, err := redis.ParseURL(s.CacheURL)
	if err != nil {
		return errors.New("the Redis settings are not valid")
	}
	values := redis.NewClient(cache)
	defer values.Close()
	return run(ctx, migrations.Services{
		Write: &apiwrite.Service{
			DB: pool, Crypt: queue.Key, Queue: queue, Clock: time.Now, Cloud: s.Cloud,
			Effects: &access.Effects{Writer: pool, Redis: values, Prefix: s.CachePrefix},
		},
		Log: func(format string, args ...any) { fmt.Printf(format+"\n", args...) },
	})
}

// migrator returns the database of the address, and the function that brings it to the schema of this release.
func migrator(address string) (*sql.DB, func(context.Context, migrations.Services) error, error) {
	if database.IsSQLite(address) {
		pool, err := database.Open(address, database.Options{})
		return pool, func(ctx context.Context, services migrations.Services) error {
			return schema.CreateSQLite(ctx, address, pool, services)
		}, err
	}
	conn, err := schema.Open(address)
	if err != nil {
		return nil, nil, err
	}
	return conn.Pool(), func(ctx context.Context, services migrations.Services) error {
		return (&schema.Migrator{DB: conn, Services: services}).Run(ctx)
	}, nil
}
