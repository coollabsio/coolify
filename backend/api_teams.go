package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiteams"
	"go.laravel.com/routing"
)

func (a *api) registerTeams(routes *routing.Router) {
	routes.Handle("GET /api/v1/teams/{id}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiteams.Team(w, r, a.db, p)
	}))
	members := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiteams.Members(w, r, a.db, p)
	})
	routes.Handle("GET /api/v1/team/members", members)
	routes.Handle("GET /api/v1/teams/current/members", members)
	routes.Handle("GET /api/v1/teams/{id}/members", members)
	tags := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiteams.Tags(w, r, a.db, p)
	})
	routes.Handle("GET /api/v1/applications/{uuid}/tags", tags)
	routes.Handle("GET /api/v1/databases/{uuid}/tags", tags)
	routes.Handle("GET /api/v1/services/{uuid}/tags", tags)
}
