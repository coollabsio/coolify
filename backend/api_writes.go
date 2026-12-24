package main

import (
	"context"
	"log"
	"net/http"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/remote"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/routing"
)

// writeAreas are the write routes behind COOLIFY_API_WRITES. Each area has a
// file api_w_<area>.go that adds itself here from init().
var writeAreas []func(*api, *routing.Router)

func registerWrites(area func(*api, *routing.Router)) { writeAreas = append(writeAreas, area) }

func (a *api) enableWrites() error {
	key, err := cryptreader.New()
	if err != nil {
		return err
	}
	a.write = &apiwrite.Service{DB: a.db, Effects: a.effects, Crypt: key, Queue: a.queue, Cloud: a.cloud, HTTP: outbound.New(a.db, a.cloud)}
	if a.queue != nil {
		a.write.Remote = remote.New(remote.Options{
			DB: a.effects.Writer, Key: key,
			Cache: remote.RedisCache{Values: a.effects.Redis, Locks: a.queue.Redis.(*redis.Client), Prefix: a.effects.Prefix},
			OnHostKeyMismatch: func(ctx context.Context, id int64) {
				if a.queue.Push(ctx, handoff.Job{Class: `App\Jobs\ServerConnectionCheckJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}}) != nil {
					log.Printf("cannot queue the connection check of server %d", id)
				}
			},
		})
	}
	return nil
}

func (a *api) registerWriteAreas(routes *routing.Router) {
	for _, area := range writeAreas {
		area(a, routes)
	}
}

// handleWrite registers one write route, for example "POST /api/v1/tags".
func (a *api) handleWrite(routes *routing.Router, pattern string, handler apiwrite.Handler) {
	handle := a.write.Handle(handler)
	routes.Handle(pattern, a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) { handle(w, r, p) }))
}
