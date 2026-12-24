package main

import (
	"net/http"
	"time"

	"app/internal/apiwriteservers"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		a.handleWrite(routes, "POST /api/v1/servers", apiwriteservers.Create)
		a.handleWrite(routes, "PATCH /api/v1/servers/{uuid}", apiwriteservers.Update)
		a.handleWrite(routes, "DELETE /api/v1/servers/{uuid}", apiwriteservers.Delete)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/validate", apiwriteservers.Validate)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/host-key/reset", apiwriteservers.ResetHostKey)
		a.handleWrite(routes, "GET /api/v1/servers/import/check", apiwriteservers.CheckImport)
		a.handleWrite(routes, "POST /api/v1/servers/import", apiwriteservers.Import)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/transfer/complete", apiwriteservers.CompleteTransfer)
		a.handleWrite(routes, "POST /api/v1/servers/{uuid}/migrate", apiwriteservers.Migrate)
		a.handleTerminal(routes, "POST /api/v1/servers/{uuid}/exec", apiwriteservers.Exec)
		a.handleWrite(routes, "POST /api/v1/servers/{server_uuid}/destinations", apiwriteservers.CreateDestination)
		a.handleWrite(routes, "PATCH /api/v1/destinations/{uuid}", apiwriteservers.UpdateDestination)
		a.handleWrite(routes, "DELETE /api/v1/destinations/{uuid}", apiwriteservers.DeleteDestination)
		// Sentinel signs in with its own token, so only the limit of the api group applies.
		push := a.write.HandleGuest(apiwriteservers.PushSentinel)
		routes.Handle("POST /api/v1/sentinel/push", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if a.limits.allow(r.Context(), w, a.client(r), a.rate, time.Now().Unix()) {
				push(w, r)
			}
		}))
	})
}
