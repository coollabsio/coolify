package main

import (
	"cmp"
	"os"

	"app/internal/apiexport"
	"go.laravel.com/routing"
)

func (a *api) registerExport(routes *routing.Router) {
	h := apiexport.Handler{DB: a.db, Root: cmp.Or(os.Getenv("COOLIFY_ROOT"), "..")}
	routes.Handle("GET /api/v1/environments/{uuid}/config/export", a.protected(h.Environment))
	routes.Handle("GET /api/v1/applications/{uuid}/config/export", a.protected(h.Application))
}
