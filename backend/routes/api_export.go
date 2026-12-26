package routes

import (
	"app/handlers/api/export"
	"app/internal/api"
	"cmp"
	"os"
)

func exportRoutes(r *api.Router) {
	h := export.Handler{DB: r.DB, Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), "..")}
	r.Get("/environments/{uuid}/config/export", adapt(h.Environment))
	r.Get("/applications/{uuid}/config/export", adapt(h.Application))
}
