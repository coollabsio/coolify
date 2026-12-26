package api

import (
	"net/http"

	"app/handlers/api/destinations"
	"app/handlers/api/servers"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterDestinations(routes *routing.Router) {
	destinations := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		destinations.Serve(w, r, a.DB, p)
	})
	routes.Handle("GET /api/v1/destinations", destinations)
	routes.Handle("GET /api/v1/destinations/{uuid}", destinations)
	routes.Handle("GET /api/v1/servers/{server_uuid}/destinations", destinations)
	routes.Handle("GET /api/v1/servers/{uuid}/proxy", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		servers.Proxy(w, r, a.DB, p)
	}))
}
