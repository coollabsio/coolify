package main

import (
	"net/http"

	"app/internal/access"
	"app/internal/apiservers"
	"go.laravel.com/routing"
)

func (a *api) registerServers(routes *routing.Router) {
	server := func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		apiservers.Serve(w, r, a.db, p, a.effects, a.cloud)
	}
	routes.Handle("GET /api/v1/servers", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/domains", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/docker-cleanup", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/docker-cleanup/executions", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/cloudflare-tunnel", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/sentinel", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/log-drains", a.protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/image-scanning", a.protected(server))
}
