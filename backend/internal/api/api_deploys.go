package api

import (
	"net/http"

	"app/handlers/api/applications"
	"app/handlers/api/deployments"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterDeploys(routes *routing.Router) {
	routes.Handle("GET /api/v1/deployments", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		deployments.Active(w, r, a.DB, p)
	}))
	routes.Handle("GET /api/v1/deployments/{uuid}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		deployments.Detail(w, r, a.DB, p)
	}))
	routes.Handle("GET /api/v1/deployments/applications/{uuid}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		deployments.History(w, r, a.DB, p)
	}))
	previews := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		applications.Previews(w, r, a.DB, p)
	})
	routes.Handle("GET /api/v1/applications/{uuid}/previews", previews)
	routes.Handle("GET /api/v1/applications/{uuid}/previews/{pull_request_id}", previews)
}
