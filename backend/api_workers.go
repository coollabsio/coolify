package main

import (
	"encoding/json"
	"net/http"

	"app/internal/access"
	"app/internal/live"
	"go.laravel.com/routing"
)

func (a *api) registerWorkers(routes *routing.Router) {
	routes.Handle("GET /api/v1/workers", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		reply := func(code int, body any) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-cache, private")
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(body)
		}
		if p.TeamID != 0 {
			reply(http.StatusForbidden, map[string]string{"message": "Workers require a root-team API token."})
			return
		}
		if !p.Admin {
			a.effects.AuditPolicyDenied(r, a.db, a.cloud, &p)
			reply(http.StatusForbidden, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
			return
		}
		// Only the effects need the queue, so a server that only reads has none.
		if a.queue != nil {
			if status, err := live.Status(r.Context(), a.queue); err == nil {
				reply(http.StatusOK, status)
				return
			}
		}
		reply(http.StatusInternalServerError, map[string]string{"message": "Server Error"})
	}))
}
