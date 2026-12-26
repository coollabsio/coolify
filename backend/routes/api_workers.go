package routes

import (
	"context"
	"errors"

	"app/handlers/api/workers"
	"app/internal/api"
	"app/internal/horizon"
	"app/internal/live"
)

func workerRoutes(r *api.Router) {
	// Only the effects need the queue, so a server that only reads has none.
	r.Instance("/workers", func(ctx context.Context, a *api.App) (any, error) {
		if a.Queue == nil {
			return nil, errors.New("no queue")
		}
		return live.Status(ctx, a.Queue)
	})
	r.Instance("/workers/failed-jobs", func(ctx context.Context, a *api.App) (any, error) {
		jobs, err := horizon.FailedJobs(ctx, a.DB, horizon.FailedLimit)
		return map[string]any{"failed_jobs": jobs}, err
	})
	r.Write("POST /workers/failed-jobs/{uuid}/retry", workers.RetryFailedJob)
	r.Write("DELETE /workers/failed-jobs/{uuid}", workers.DeleteFailedJob)
}
