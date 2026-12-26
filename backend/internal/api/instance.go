package api

import (
	"context"
	"encoding/json"
	"net/http"

	"app/internal/access"
)

// instance is Protected for a route that only an instance admin with a token of the root team reads.
func (a *App) instance(read func(context.Context, *App) (any, error)) http.HandlerFunc {
	return a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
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
			a.Effects.AuditPolicyDenied(r, a.DB, a.Cloud, &p)
			reply(http.StatusForbidden, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
			return
		}
		body, err := read(r.Context(), a)
		if err != nil {
			reply(http.StatusInternalServerError, map[string]string{"message": "Server Error"})
			return
		}
		reply(http.StatusOK, body)
	})
}
