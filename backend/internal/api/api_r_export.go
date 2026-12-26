package api

import (
	"cmp"
	"os"

	"app/handlers/api/export"
	"go.laravel.com/routing"
)

func (a *App) RegisterExport(routes *routing.Router) {
	h := export.Handler{DB: a.DB, Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), "..")}
	routes.Handle("GET /api/v1/environments/{uuid}/config/export", a.Protected(h.Environment))
	routes.Handle("GET /api/v1/applications/{uuid}/config/export", a.Protected(h.Application))
}
