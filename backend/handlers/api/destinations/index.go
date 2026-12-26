// Package destinations has the Docker destination routes of the API.
package destinations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/api"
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

func Index(c *api.Context) { index(c, "") }

// OfServer lists the destinations of one server.
func OfServer(c *api.Context) { index(c, c.R.PathValue("server_uuid")) }

func index(c *api.Context, server string) {
	items, err := list(c.R.Context(), c.DB, c.P.TeamID, server, "")
	reply(c.W, items, err, `No query results for model [App\Models\Server].`)
}

func Show(c *api.Context) {
	items, err := list(c.R.Context(), c.DB, c.P.TeamID, "", c.R.PathValue("uuid"))
	// PHP tries a standalone destination before a swarm destination.
	if len(items) == 0 && err == nil {
		err = sql.ErrNoRows
	}
	if err != nil {
		reply(c.W, nil, err, `No query results for model [App\Models\SwarmDocker].`)
		return
	}
	reply(c.W, items[0], nil, "")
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
