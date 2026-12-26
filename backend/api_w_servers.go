package main

import (
	"net/http"
	"time"

	"app/handlers/api/destinations"
	"app/handlers/api/servers"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "POST /api/v1/servers", servers.Create)
		a.handleWrite(routes, "PATCH /api/v1/servers/{uuid}", servers.Update)
		a.handleWrite(routes, "DELETE /api/v1/servers/{uuid}", servers.Delete)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/validate", servers.Validate)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/host-key/reset", servers.ResetHostKey)
		a.handleWrite(routes, "GET /api/v1/servers/import/check", servers.CheckImport)
		a.handleWrite(routes, "POST /api/v1/servers/import", servers.Import)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/transfer/complete", servers.CompleteTransfer)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/migrate", servers.Migrate)
		a.handleTerminal(routes, "POST /api/v1/servers/{uuid}/exec", servers.Exec)
		a.handleWrite(routes, "POST /api/v1/servers/{server_uuid}/destinations", destinations.Create)
		a.handleWrite(routes, "PATCH /api/v1/destinations/{uuid}", destinations.Update)
		a.handleWrite(routes, "DELETE /api/v1/destinations/{uuid}", destinations.Delete)
		// Sentinel signs in with its own token, so only the limit of the api group applies.
		push := a.write.HandleGuest(servers.PushSentinel)
		routes.Handle("POST /api/v1/sentinel/push", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if a.limits.allow(r.Context(), w, a.client(r), a.rate, time.Now().Unix()) {
				push(w, r)
			}
		}))
	})
}
