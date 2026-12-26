package routes

import (
	"app/handlers/api/export"
	"app/internal/api"
)

func exportRoutes(r *api.Router) {
	r.Get("/environments/{uuid}/config/export", export.Environment)
	r.Get("/applications/{uuid}/config/export", export.Application)
}
