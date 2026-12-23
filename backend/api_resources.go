package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiresources"
	"go.laravel.com/routing"
)

func (a *api) registerResources(routes *routing.Router) {
	routes.Handle("GET /api/v1/resources", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiresources.Serve(w, r, a.db, p)
	}))
}
