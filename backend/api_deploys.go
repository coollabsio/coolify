package main

import (
	"net/http"

	"app/handlers/api/applications"
	"app/handlers/api/deployments"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerDeploys(routes *routing.Router) {
	routes.Handle("GET /api/v1/deployments", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		deployments.Active(w, r, a.db, p)
	}))
	routes.Handle("GET /api/v1/deployments/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		deployments.Detail(w, r, a.db, p)
	}))
	routes.Handle("GET /api/v1/deployments/applications/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		deployments.History(w, r, a.db, p)
	}))
	previews := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		applications.Previews(w, r, a.db, p)
	})
	routes.Handle("GET /api/v1/applications/{uuid}/previews", previews)
	routes.Handle("GET /api/v1/applications/{uuid}/previews/{pull_request_id}", previews)
}
