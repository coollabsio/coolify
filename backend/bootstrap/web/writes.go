package web

import (
	"context"
	"log"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/webauth"

	// The model events of these packages run in each write.
	_ "app/internal/application"
	_ "app/internal/composestore"
	_ "app/internal/deployqueue"
	_ "app/internal/envvars"
	_ "app/internal/previews"
	_ "app/internal/storages"

	"github.com/redis/go-redis/v9"
)

// enableWrites connects the write service of the form actions: the same parts as the write routes of the API. It needs
// COOLIFY_QUEUE_URL, REDIS_PREFIX and HORIZON_PREFIX. Close the Redis client of the queue at the end.
func enableWrites(app *webauth.App, db, transactions *sqltext.DB, cache *redis.Client) (*handoff.Queue, error) {
	queue, err := handoff.FromEnv()
	if err != nil {
		return nil, err
	}
	effects := &access.Effects{Writer: transactions, Redis: cache, Prefix: app.CachePrefix}
	cloud := config.Get().Cloud
	app.Write = &apiwrite.Service{Cloud: cloud, DB: db, Effects: effects, Crypt: app.Crypt, Queue: queue, HTTP: outbound.New(db, cloud), Debug: app.Env == "testing"}
	app.Write.Remote = remote.New(remote.Options{
		DB: db, Key: app.Crypt, Cache: remote.RedisCache{Values: cache, Locks: queue.Redis.(*redis.Client), Prefix: app.CachePrefix},
		OnHostKeyMismatch: func(ctx context.Context, id int64) {
			if queue.Push(ctx, handoff.Job{Class: `App\Jobs\ServerConnectionCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}}) != nil {
				log.Printf("cannot queue the connection check of server %d", id)
			}
		},
	})
	return queue, nil
}
