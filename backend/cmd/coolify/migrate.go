package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/schema"
	_ "github.com/jackc/pgx/v5/stdlib"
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
	conn, err := schema.Open(s.Database.URL)
	if err != nil {
		return errors.New("the database settings are not valid")
	}
	defer conn.Close()
	pool := conn.Pool()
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
	m := &schema.Migrator{
		DB: conn,
		Services: migrations.Services{
			Write: &apiwrite.Service{
				DB: pool, Crypt: queue.Key, Queue: queue, Clock: time.Now, Cloud: s.Cloud,
				Effects: &access.Effects{Writer: pool, Redis: values, Prefix: s.CachePrefix},
			},
			Log: func(format string, args ...any) { fmt.Printf(format+"\n", args...) },
		},
	}
	return m.Run(ctx)
}
