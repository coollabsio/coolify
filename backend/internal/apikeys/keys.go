// Package apikeys reads the SSH keys of a team.
package apikeys

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"app/internal/access"
	"app/internal/cryptreader"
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

// Serve decrypts each key to derive its public part. Only a token of an admin
// with read:sensitive receives the private key itself.
func (h Handler) Serve(w http.ResponseWriter, r *http.Request, p access.Principal) {
	uuid := r.PathValue("uuid")
	rows, err := h.DB.QueryContext(r.Context(), `
        SELECT k.private_key,jsonb_build_object('id',k.id,'uuid',k.uuid,'name',k.name,'description',k.description,
            'is_git_related',k.is_git_related,'team_id',k.team_id,'fingerprint',k.fingerprint,
            'created_at',to_char(k.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
            'updated_at',to_char(k.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
        FROM private_keys k WHERE k.team_id=$1 AND ($2='' OR k.uuid=$2) ORDER BY k.id`, p.TeamID, uuid)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	reader, err := cryptreader.New()
	if err != nil {
		failure(w)
		return
	}
	items := []map[string]any{}
	for rows.Next() {
		var encrypted string
		var raw []byte
		var item map[string]any
		if rows.Scan(&encrypted, &raw) != nil || json.Unmarshal(raw, &item) != nil {
			failure(w)
			return
		}
		private, err := cryptreader.String(reader, encrypted)
		if err != nil {
			failure(w)
			return
		}
		key := inspect(private)
		item["public_key"], item["key_type"], item["key_bits"], item["is_weak"] = key.public, key.kind, key.bits, key.weak
		if p.Sensitive {
			item["private_key"] = private
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	if uuid == "" {
		respond(w, 200, items)
		return
	}
	if len(items) == 0 {
		respond(w, 404, map[string]string{"message": "Private Key not found."})
		return
	}
	// A key of the root team can open the Coolify host.
	if p.TeamID == 0 && !p.Admin {
		h.Effects.AuditPolicyDenied(r, h.DB, h.Cloud, &p)
		respond(w, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
		return
	}
	respond(w, 200, items[0])
}
