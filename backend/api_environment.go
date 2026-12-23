package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apienvironment"
	"go.laravel.com/routing"
)

func (a *api) registerEnvironment(routes *routing.Router) {
	routes.Handle("GET /api/v1/projects/{uuid}/{environment_name_or_uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apienvironment.Serve(w, r, a.db, p)
	}))
}
