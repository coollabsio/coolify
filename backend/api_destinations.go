package main

import (
	"net/http"

	"app/handlers/api/destinations"
	"app/handlers/api/servers"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *api) registerDestinations(routes *routing.Router) {
	destinations := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		destinations.Serve(w, r, a.db, p)
	})
	routes.Handle("GET /api/v1/destinations", destinations)
	routes.Handle("GET /api/v1/destinations/{uuid}", destinations)
	routes.Handle("GET /api/v1/servers/{server_uuid}/destinations", destinations)
	routes.Handle("GET /api/v1/servers/{uuid}/proxy", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		servers.Proxy(w, r, a.db, p)
	}))
}
