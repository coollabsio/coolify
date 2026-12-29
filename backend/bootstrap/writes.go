package bootstrap

import (
	"context"
	"log"

	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/remote"

	"github.com/redis/go-redis/v9"
)

func EnableWrites(a *api.App) error {
	key, err := cryptreader.New()
	if err != nil {
		return err
	}
	a.Write = &apiwrite.Service{DB: a.DB, Effects: a.Effects, Crypt: key, Queue: a.Queue, Cloud: a.Cloud, HTTP: outbound.New(a.DB, a.Cloud)}
	if a.Queue != nil {
		a.Write.Remote = remote.New(remote.Options{
			DB: a.Effects.Writer, Key: key,
			Cache: remote.RedisCache{Values: a.Effects.Redis, Locks: a.Queue.Redis.(*redis.Client), Prefix: a.Effects.Prefix},
			OnHostKeyMismatch: func(ctx context.Context, id int64) {
				if a.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\ServerConnectionCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}}) != nil {
					log.Printf("cannot queue the connection check of server %d", id)
				}
			},
		})
	}
	return nil
}
