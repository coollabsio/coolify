package api

import (
	"net/http"

	"app/handlers/api/servers"
	"app/internal/access"
	"go.laravel.com/routing"
)

func (a *App) RegisterServers(routes *routing.Router) {
	server := func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		servers.Serve(w, r, a.DB, p, a.Effects, a.Cloud)
	}
	routes.Handle("GET /api/v1/servers", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/domains", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/docker-cleanup", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/docker-cleanup/executions", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/cloudflare-tunnel", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/sentinel", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/log-drains", a.Protected(server))
	routes.Handle("GET /api/v1/servers/{uuid}/image-scanning", a.Protected(server))
}
