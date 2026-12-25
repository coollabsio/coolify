package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/horizon"
	"app/internal/live"
	"go.laravel.com/routing"
)

func (a *api) registerWorkers(routes *routing.Router) {
	// Only the effects need the queue, so a server that only reads has none.
	a.handleInstance(routes, "GET /api/v1/workers", func(ctx context.Context) (any, error) {
		if a.queue == nil {
			return nil, errors.New("no queue")
		}
		return live.Status(ctx, a.queue)
	})
	a.handleInstance(routes, "GET /api/v1/workers/failed-jobs", func(ctx context.Context) (any, error) {
		jobs, err := horizon.FailedJobs(ctx, a.db, horizon.FailedLimit)
		return map[string]any{"failed_jobs": jobs}, err
	})
}

// handleInstance registers a route that only an instance admin with a token of the root team reads.
func (a *api) handleInstance(routes *routing.Router, pattern string, read func(context.Context) (any, error)) {
	routes.Handle(pattern, a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		reply := func(code int, body any) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-cache, private")
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(body)
		}
		if p.TeamID != 0 {
			reply(http.StatusForbidden, map[string]string{"message": "Workers require a root-team API token."})
			return
		}
		if !p.Admin {
			a.effects.AuditPolicyDenied(r, a.db, a.cloud, &p)
			reply(http.StatusForbidden, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
			return
		}
		body, err := read(r.Context())
		if err != nil {
			reply(http.StatusInternalServerError, map[string]string{"message": "Server Error"})
			return
		}
		reply(http.StatusOK, body)
	}))
}
