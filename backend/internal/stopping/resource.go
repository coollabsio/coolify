package stopping

import (
	"context"
	"database/sql"
	"errors"
)

// Tables has the models that LoadResource reads.
var Tables = map[string]string{
	"Application":          "applications",
	"Service":              "services",
	"StandalonePostgresql": "standalone_postgresqls",
	"StandaloneRedis":      "standalone_redis",
	"StandaloneMongodb":    "standalone_mongodbs",
	"StandaloneMysql":      "standalone_mysqls",
	"StandaloneMariadb":    "standalone_mariadbs",
	"StandaloneKeydb":      "standalone_keydbs",
	"StandaloneDragonfly":  "standalone_dragonflies",
	"StandaloneClickhouse": "standalone_clickhouses",
	"StandaloneInfluxdb":   "standalone_influxdbs",
	"StandaloneSqlite":     "standalone_sqlites",
}

// LoadResource reads a resource by its class name in App\Models, also one in the trash. It returns nil when the row is
// gone. on replaces the server of the destination, for a server in the trash that the job deletes.
func LoadResource(ctx context.Context, db *sql.DB, model string, id int64, on *Server) (*Resource, error) {
	table, ok := Tables[model]
	if !ok {
		return nil, errUnknownResource
	}
	r := &Resource{Class: `App\Models\` + model, Table: table, ID: id}
	var server, team sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT r.uuid, r.name, coalesce((to_jsonb(r)->>'is_public')::boolean, false), coalesce(d.server_id, w.server_id), p.team_id
 FROM `+table+` r LEFT JOIN environments e ON e.id=r.environment_id LEFT JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
 WHERE r.id=$1`, id).Scan(&r.UUID, &r.Name, &r.Public, &server, &team)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if team.Valid {
		r.TeamID = &team.Int64
	}
	switch {
	case !server.Valid:
	case on != nil && on.ID == server.Int64:
		r.Server = on
	default:
		if r.Server, err = LoadServer(ctx, db, server.Int64, false); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func scanIDs(rows *sql.Rows) ([]int64, error) {
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
