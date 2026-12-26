package api

import (
	"net/http"

	"app/handlers/api/tags"
	"app/handlers/api/teams"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterTeams(routes *routing.Router) {
	routes.Handle("GET /api/v1/teams/{id}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		teams.Team(w, r, a.DB, p)
	}))
	members := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		teams.Members(w, r, a.DB, p)
	})
	routes.Handle("GET /api/v1/team/members", members)
	routes.Handle("GET /api/v1/teams/current/members", members)
	routes.Handle("GET /api/v1/teams/{id}/members", members)
	tags := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		tags.OfResource(w, r, a.DB, p)
	})
	routes.Handle("GET /api/v1/applications/{uuid}/tags", tags)
	routes.Handle("GET /api/v1/databases/{uuid}/tags", tags)
	routes.Handle("GET /api/v1/services/{uuid}/tags", tags)
}
