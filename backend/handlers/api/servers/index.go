package servers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"app/internal/access"
	"app/internal/apiview"
	"app/internal/metadata"
)

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, effects *access.Effects, cloud bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	uuid := r.PathValue("uuid")
	ctx := r.Context()
	var result any
	var err error
	if uuid == "" {
		result, err = listServers(ctx, db, p)
	} else {
		_, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/servers/"), "/")
		switch action {
		case "":
			var server apiview.ServerObject
			server, err = apiview.ReadServer(db.QueryRowContext(ctx, apiview.ServerProjection(p, false, false)+" AND s.uuid=$2", p.TeamID, uuid), p, false, false)
			if v := r.URL.Query().Get("resources"); err == nil && v != "" && v != "0" {
				server["resources"], err = metadata.ServerResources(ctx, db, p, uuid)
			}
			result = server
		case "domains":
			result, err = domains(r, db, p, uuid)
		case "docker-cleanup/executions":
			result, err = executions(w, r, db, p, uuid)
		default:
			result, err = setting(ctx, db, p, effects, uuid, action)
		}
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(404)
		result = apiview.ServerObject{"message": "Server not found."}
	case errors.Is(err, errAppNotFound):
		w.WriteHeader(404)
		result = apiview.ServerObject{"message": "Application not found."}
	case errors.Is(err, errForbidden):
		effects.AuditPolicyDenied(r, db, cloud, &p)
		w.WriteHeader(403)
		result = apiview.ServerObject{"message": "You are not authorized to perform this action.", "error": "Unauthorized"}
	case err != nil:
		w.WriteHeader(500)
		result = apiview.ServerObject{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(result)
}

var errForbidden = errors.New("server role required")

func listServers(ctx context.Context, db *sql.DB, p access.Principal) ([]apiview.ServerObject, error) {
	rows, err := db.QueryContext(ctx, apiview.ServerProjection(p, true, false)+` ORDER BY s.id`, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []apiview.ServerObject{}
	for rows.Next() {
		server, err := apiview.ReadServer(rows, p, true, false)
		if err != nil {
			return nil, err
		}
		if p.CanAccessServer(server["uuid"].(string)) {
			items = append(items, server)
		}
	}
	return items, rows.Err()
}
