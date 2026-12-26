package routes

import (
	"app/handlers/api/workers"
	"app/internal/api"
)

func workerRoutes(r *api.Router) {
	r.Instance("/workers", workers.Status)
	r.Instance("/workers/failed-jobs", workers.FailedJobs)
	r.Write("POST /workers/failed-jobs/{uuid}/retry", workers.RetryFailedJob)
	r.Write("DELETE /workers/failed-jobs/{uuid}", workers.DeleteFailedJob)
}
