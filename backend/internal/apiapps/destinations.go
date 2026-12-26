package apiapps

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"strings"

	"app/internal/apiview"
	"app/internal/metadata"
)

// Match both destination type and ID. IDs overlap between Docker and Swarm.
// A stale or inconsistent pivot must never join a destination on another team.
const destinationSQL = `
WITH targets AS (
 SELECT id,uuid,name,network,server_id,created_at,updated_at,'App\Models\StandaloneDocker' AS kind FROM standalone_dockers
 UNION ALL
 SELECT id,uuid,name,network,server_id,created_at,updated_at,'App\Models\SwarmDocker' FROM swarm_dockers
), locations AS (
 SELECT destination_id,destination_type,NULL::bigint AS extra_server,NULL::text AS status,0 AS pos FROM applications WHERE id=$1
 UNION ALL
 SELECT standalone_docker_id,'App\Models\StandaloneDocker',server_id,status,id FROM additional_destinations WHERE application_id=$1
)
SELECT row_to_json(d),s.uuid,s.id,d.id,x.status
FROM locations x JOIN targets d ON d.kind=x.destination_type AND x.destination_id=d.id
JOIN servers s ON s.id=d.server_id AND s.team_id=$2 AND s.deleted_at IS NULL
WHERE x.extra_server IS NULL OR x.extra_server=s.id
ORDER BY x.pos`

type destination struct {
	data         map[string]any
	uuid         string
	serverID, id int64
	status       *string
}

func (q *reader) locations(ctx context.Context, id int64) ([]destination, error) {
	rows, err := q.db.QueryContext(ctx, destinationSQL, id, q.p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var locations []destination
	for rows.Next() {
		var raw string
		var d destination
		if err := rows.Scan(&raw, &d.uuid, &d.serverID, &d.id, &d.status); err != nil {
			return nil, err
		}
		d.data, err = decode(raw)
		if err != nil {
			return nil, err
		}
		delete(d.data, "kind")
		locations = append(locations, d)
	}
	return locations, rows.Err()
}

func (q *reader) destinations(ctx context.Context, id int64) ([]map[string]any, error) {
	locations, err := q.locations(ctx, id)
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for _, d := range locations {
		result = append(result, map[string]any{"uuid": d.data["uuid"], "name": d.data["name"], "network": d.data["network"], "server_uuid": d.uuid, "server_id": d.serverID, "is_primary": d.status == nil})
	}
	return result, nil
}

func functional(server map[string]any) bool {
	settings, _ := server["settings"].(map[string]any)
	ip, _ := server["ip"].(string)
	return settings["is_reachable"] == true && settings["is_usable"] == true && settings["force_disabled"] == false && strings.TrimSpace(ip) != "" && ip != "1.2.3.4" && ip != "0.0.0.0" && ip != "::"
}

func (q *reader) attachServers(ctx context.Context, data map[string]any, id int64, environment bool) error {
	locations, err := q.locations(ctx, id)
	if err != nil {
		return err
	}
	var replicas []string
	additional := []map[string]any{}
	healthy := false
	data["destination"] = nil
	for _, d := range locations {
		server, ok := q.servers[d.serverID]
		if !ok {
			if environment || d.status != nil {
				server, err = apiview.NestedServerPublicSettings(ctx, q.db, q.p, d.serverID)
			} else {
				server, err = apiview.NestedServer(ctx, q.db, q.p, d.serverID)
			}
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			q.servers[d.serverID] = server
		}
		if d.status == nil {
			healthy = functional(server)
			d.data["server"] = server
			data["destination"] = d.data
			continue
		}
		child := maps.Clone(server)
		if !healthy {
			delete(child, "settings")
		} else {
			healthy = functional(server)
		}
		child["pivot"] = map[string]any{"application_id": id, "server_id": d.serverID, "standalone_docker_id": d.id, "status": *d.status}
		additional = append(additional, child)
		replicas = append(replicas, *d.status)
	}
	data["server_status"] = healthy
	data["additional_servers"] = additional
	data["additional_servers_count"] = len(additional)
	data["additional_networks_count"] = len(additional)
	status, _ := data["status"].(string)
	data["status"] = metadata.DestinationStatus(status, replicas)
	return nil
}
