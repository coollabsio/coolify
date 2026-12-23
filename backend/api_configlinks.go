package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiconfiglinks"
	"go.laravel.com/routing"
)

func (a *api) registerConfigLinks(routes *routing.Router) {
	routes.Handle("GET /api/v1/config/links/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiconfiglinks.Serve(w, r, a.db, p, false)
	}))
	routes.Handle("GET /api/v1/config/links/{uuid}/revisions", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiconfiglinks.Serve(w, r, a.db, p, true)
	}))
}
