package credentials

import (
	"encoding/json"
	"net/http"

	"app/internal/api"
)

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

func deny(c *api.Context) {
	c.Effects.AuditPolicyDenied(c.R, c.DB, c.Cloud, &c.P)
	respond(c.W, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
}

func replyFirst(w http.ResponseWriter, kind string, items []json.RawMessage) {
	if len(items) == 0 {
		missing(w, kind)
	} else {
		respond(w, 200, items[0])
	}
}
