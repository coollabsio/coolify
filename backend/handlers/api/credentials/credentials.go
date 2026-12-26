// Package credentials reads team-owned credential metadata.
package credentials

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"app/internal/access"
)

type Handler struct {
	DB      *sql.DB
	Effects *access.Effects
	Cloud   bool
}

func respond(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(result)
}

func failure(w http.ResponseWriter) {
	respond(w, 500, map[string]string{"message": "Server Error"})
}

func missing(w http.ResponseWriter, kind string) {
	respond(w, 404, map[string]string{"message": kind + " not found."})
}

func (h Handler) deny(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.Effects.AuditPolicyDenied(r, h.DB, h.Cloud, &p)
	respond(w, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
}

func result(w http.ResponseWriter, uuid, kind string, items []json.RawMessage) {
	if uuid == "" {
		respond(w, 200, items)
	} else if len(items) == 0 {
		missing(w, kind)
	} else {
		respond(w, 200, items[0])
	}
}
