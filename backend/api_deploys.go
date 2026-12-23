package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apideploys"
	"go.laravel.com/routing"
)

func (a *api) registerDeploys(routes *routing.Router) {
	routes.Handle("GET /api/v1/deployments", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apideploys.Active(w, r, a.db, p)
	}))
	routes.Handle("GET /api/v1/deployments/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apideploys.Detail(w, r, a.db, p)
	}))
	routes.Handle("GET /api/v1/deployments/applications/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apideploys.History(w, r, a.db, p)
	}))
	previews := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apideploys.Previews(w, r, a.db, p)
	})
	routes.Handle("GET /api/v1/applications/{uuid}/previews", previews)
	routes.Handle("GET /api/v1/applications/{uuid}/previews/{pull_request_id}", previews)
}
