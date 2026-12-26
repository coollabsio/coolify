package main

import (
	"net/http"

	"app/handlers/api/resources"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerResources(routes *routing.Router) {
	routes.Handle("GET /api/v1/resources", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		resources.Serve(w, r, a.db, p)
	}))
}
