package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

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
	if !config.Bool("MIGRATION_ENABLED", true) {
		fmt.Println("Migration is disabled on this server.")
		return nil
	}
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		return errors.New("the database settings are not valid")
	}
	defer db.Close()
	queue, err := handoff.FromEnv()
	if err != nil {
		return err
	}
	defer queue.Redis.Close()
	cache, err := redis.ParseURL(os.Getenv("COOLIFY_CACHE_URL"))
	if err != nil {
		return errors.New("the Redis settings are not valid")
	}
	values := redis.NewClient(cache)
	defer values.Close()
	m := &schema.Migrator{
		DB: db,
		Write: &apiwrite.Service{
			DB: db, Crypt: queue.Key, Queue: queue, Clock: time.Now, Cloud: config.Bool("COOLIFY_CLOUD", false),
			Effects: &access.Effects{Writer: db, Redis: values, Prefix: os.Getenv("REDIS_PREFIX") + os.Getenv("CACHE_PREFIX")},
		},
		Log: func(format string, args ...any) { fmt.Printf(format+"\n", args...) },
	}
	return m.Run(ctx)
}
