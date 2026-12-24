// Package apidestinations handles Docker destination and saved proxy reads.
package apidestinations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"app/internal/access"
)

type destination struct {
	UUID       string  `json:"uuid"`
	Name       string  `json:"name"`
	Network    string  `json:"network"`
	Type       string  `json:"type"`
	ServerUUID string  `json:"server_uuid"`
	CreatedAt  *string `json:"created_at"`
	UpdatedAt  *string `json:"updated_at"`
}

func reply(w http.ResponseWriter, result any, err error, missing string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		result = map[string]string{"message": missing}
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		result = map[string]string{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(result)
}

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	uuid, server := r.PathValue("uuid"), r.PathValue("server_uuid")
	items, err := list(r.Context(), db, p.TeamID, server, uuid)
	if uuid != "" {
		// PHP tries a standalone destination before a swarm destination.
		if len(items) == 0 && err == nil {
			err = sql.ErrNoRows
		}
		if err != nil {
			reply(w, nil, err, `No query results for model [App\Models\SwarmDocker].`)
			return
		}
		reply(w, items[0], nil, "")
		return
	}
	reply(w, items, err, `No query results for model [App\Models\Server].`)
}

func list(ctx context.Context, db *sql.DB, team int64, server, uuid string) ([]destination, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT d.uuid,d.name,d.network,d.kind,s.uuid,
			to_char(d.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
			to_char(d.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
		FROM servers s JOIN (
			SELECT id,server_id,uuid,name,network,created_at,updated_at,'standalone' AS kind FROM standalone_dockers
			UNION ALL
			SELECT id,server_id,uuid,name,network,created_at,updated_at,'swarm' FROM swarm_dockers
		) d ON d.server_id=s.id
		WHERE s.team_id=$1 AND s.deleted_at IS NULL
		  AND ($2='' OR s.uuid=$2) AND ($3='' OR d.uuid=$3)
		ORDER BY d.kind,d.id`, team, server, uuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []destination{}
	for rows.Next() {
		var d destination
		if err := rows.Scan(&d.UUID, &d.Name, &d.Network, &d.Type, &d.ServerUUID, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A server without networks has an empty list. A foreign or missing server is 404.
	if server != "" && len(items) == 0 {
		var id int64
		err = db.QueryRowContext(ctx, `SELECT id FROM servers WHERE team_id=$1 AND uuid=$2 AND deleted_at IS NULL`, team, server).Scan(&id)
	}
	return items, err
}

func Proxy(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	result, err := ProxySettings(r.Context(), db, p, r.PathValue("uuid"))
	reply(w, result, err, "Server not found.")
}

// ProxySettings is the reply of the proxy routes of a server. db is a *sql.DB or a *sql.Tx.
func ProxySettings(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, p access.Principal, server string) (map[string]any, error) {
	var kind, status, redirectURL, page, resolver, configuration *string
	var redirect, exact bool
	var unknown int
	// Read only saved settings. Never fetch the configuration from the host.
	err := db.QueryRowContext(ctx, `
		SELECT s.proxy->>'type',s.proxy->>'status',
			CASE WHEN s.proxy->'redirect_enabled' IS NULL THEN true
			     ELSE COALESCE(s.proxy->>'redirect_enabled' NOT IN ('false','0',''),false) END,
			s.proxy->>'redirect_url',
			CASE WHEN s.proxy->>'unknown_host_status'='404' THEN 404 ELSE 503 END,
			s.proxy_error_page,COALESCE(ss.generate_exact_labels,false),ss.traefik_certificate_resolver,
			CASE WHEN $3 THEN s.proxy->>'last_saved_proxy_configuration' END
		FROM servers s LEFT JOIN server_settings ss ON ss.server_id=s.id
		WHERE s.team_id=$1 AND s.uuid=$2 AND s.deleted_at IS NULL`, p.TeamID, server, p.Sensitive).Scan(
		&kind, &status, &redirect, &redirectURL, &unknown, &page, &exact, &resolver, &configuration)
	if resolver != nil && (*resolver == "none" || strings.TrimSpace(*resolver) == "") {
		resolver = nil
	}
	result := map[string]any{
		"proxy_type": kind, "status": status, "redirect_enabled": redirect, "redirect_url": redirectURL,
		"unknown_host_status": unknown, "proxy_error_page": page, "generate_exact_labels": exact, "traefik_certificate_resolver": resolver,
	}
	if p.Sensitive {
		if configuration != nil && strings.TrimSpace(*configuration) == "" {
			configuration = nil
		}
		result["configuration"] = configuration
	}
	return result, err
}
