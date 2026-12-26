package main

import (
	"cmp"
	"os"

	"app/handlers/api/export"
	"go.laravel.com/routing"
)

func (a *api) registerExport(routes *routing.Router) {
	h := export.Handler{DB: a.db, Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), "..")}
	routes.Handle("GET /api/v1/environments/{uuid}/config/export", a.protected(h.Environment))
	routes.Handle("GET /api/v1/applications/{uuid}/config/export", a.protected(h.Application))
}
