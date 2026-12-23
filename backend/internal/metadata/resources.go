package metadata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/access"
	"app/internal/scopes"
)

type resource struct {
	ID        int64   `json:"id"`
	UUID      string  `json:"uuid"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
	Status    string  `json:"status"`
}

func Resources(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, uuid string) {
	items, err := serverResources(r.Context(), db, p, uuid)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"message": "Server not found."})
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"message": "Server Error"})
	default:
		json.NewEncoder(w).Encode(items)
	}
}

// A server grant permits this route. The model scopes still filter each row.
func visibleResource(p access.Principal, project, environment, uuid string) bool {
	for _, layer := range p.Layers {
		if !slices.ContainsFunc(layer, func(loc scopes.Location) bool {
			return loc.Project == project && (loc.Environment == "" || loc.Environment == environment) && (loc.Resource == "" || loc.Resource == uuid)
		}) {
			return false
		}
	}
	return true
}

func serverResources(ctx context.Context, db *sql.DB, p access.Principal, uuid string) ([]resource, error) {
	var id int64
	err := db.QueryRowContext(ctx, `SELECT id FROM servers WHERE team_id=$1 AND uuid=$2 AND deleted_at IS NULL`, p.TeamID, uuid).Scan(&id)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, resourceQuery, id, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []resource{}
	for rows.Next() {
		var v resource
		var project, environment string
		var raw []byte
		if err := rows.Scan(&v.ID, &v.UUID, &v.Name, &v.Type, &v.CreatedAt, &v.UpdatedAt, &v.Status, &project, &environment, &raw); err != nil {
			return nil, err
		}
		if !visibleResource(p, project, environment, v.UUID) {
			continue
		}
		var children []string
		if raw != nil {
			if err := json.Unmarshal(raw, &children); err != nil {
				return nil, err
			}
		}
		if v.Type == "service" {
			if v.Status == "" {
				v.Status = serviceStatus(children)
			}
		} else {
			v.Status = destinationStatus(v.Status, children)
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

// Preserve Server::definedResources order. A swarm and a standalone destination
// may share the same numeric ID. Only a matching type and ID identify a host.
const resourceQuery = `
WITH destinations AS (
    SELECT id, 'App\Models\StandaloneDocker' AS kind FROM standalone_dockers WHERE server_id=$1
    UNION ALL SELECT id, 'App\Models\SwarmDocker' FROM swarm_dockers WHERE server_id=$1
), deployed AS (
    SELECT 1 AS pos, 'application' AS kind, id, uuid, name, created_at, updated_at, status, environment_id, destination_type, destination_id FROM applications WHERE deleted_at IS NULL
    UNION ALL SELECT 3,'standalone-postgresql',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_postgresqls WHERE deleted_at IS NULL AND id<>0
    UNION ALL SELECT 4,'standalone-redis',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_redis WHERE deleted_at IS NULL
    UNION ALL SELECT 5,'standalone-mongodb',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_mongodbs WHERE deleted_at IS NULL
    UNION ALL SELECT 6,'standalone-mysql',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_mysqls WHERE deleted_at IS NULL
    UNION ALL SELECT 7,'standalone-mariadb',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_mariadbs WHERE deleted_at IS NULL
    UNION ALL SELECT 8,'standalone-keydb',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_keydbs WHERE deleted_at IS NULL
    UNION ALL SELECT 9,'standalone-dragonfly',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_dragonflies WHERE deleted_at IS NULL
    UNION ALL SELECT 10,'standalone-clickhouse',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_clickhouses WHERE deleted_at IS NULL
    UNION ALL SELECT 11,'standalone-influxdb',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_influxdbs WHERE deleted_at IS NULL
    UNION ALL SELECT 12,'standalone-sqlite',id,uuid,name,created_at,updated_at,status,environment_id,destination_type,destination_id FROM standalone_sqlites WHERE deleted_at IS NULL
), resources AS (
    SELECT r.pos,r.kind,r.id,r.uuid,r.name,r.created_at,r.updated_at,r.status,r.environment_id
    FROM deployed r JOIN destinations d ON d.id=r.destination_id AND d.kind=r.destination_type
    UNION ALL SELECT 1,'application',id,uuid,name,created_at,updated_at,status,environment_id
    FROM applications WHERE deleted_at IS NULL AND id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)
    UNION ALL SELECT 13,'service',id,uuid,name,created_at,updated_at,'',environment_id FROM services WHERE deleted_at IS NULL AND server_id=$1
)
SELECT r.id,r.uuid,r.name,r.kind,
    to_char(r.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),to_char(r.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
    CASE WHEN r.kind='service' AND (
        SELECT properties->>'status' IN ('queued','in_progress') AND
            COALESCE(updated_at,created_at) > (CURRENT_TIMESTAMP AT TIME ZONE 'UTC') -
                CASE WHEN properties->>'status'='queued' THEN interval '600 seconds' ELSE interval '900 seconds' END
        FROM activity_log WHERE properties->>'type_uuid'=r.uuid ORDER BY created_at DESC LIMIT 1
    ) THEN 'starting:unhealthy' ELSE r.status END,
    p.uuid,e.uuid,
    CASE r.kind WHEN 'application' THEN (
        SELECT json_agg(a.status) FROM additional_destinations a JOIN servers s ON s.id=a.server_id
        WHERE a.application_id=r.id AND s.deleted_at IS NULL AND s.team_id=$2
    ) WHEN 'service' THEN (
        SELECT json_agg(CASE WHEN exclude_from_status THEN status||':excluded' ELSE status END)
        FROM (
            SELECT status,exclude_from_status FROM service_applications WHERE service_id=r.id AND deleted_at IS NULL AND NOT is_removed_from_compose
            UNION ALL SELECT status,exclude_from_status FROM service_databases WHERE service_id=r.id AND deleted_at IS NULL AND NOT is_removed_from_compose
        ) parts
    ) END
FROM resources r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
WHERE p.team_id=$2 ORDER BY r.pos,r.id`

func destinationStatus(main string, replicas []string) string {
	if len(replicas) == 0 {
		if state, rest, ok := strings.Cut(main, "("); ok {
			health, _, _ := strings.Cut(rest, ")")
			return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
		}
		if state, health, ok := strings.Cut(main, ":"); ok {
			return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
		}
		return main + ":unhealthy"
	}
	state, health, ok := strings.Cut(main, ":")
	if !ok {
		health = main
	}
	overall, condition := state, health
	for _, replica := range replicas {
		s, h, hasHealth := strings.Cut(replica, ":")
		if s != state {
			overall = "degraded"
		}
		if hasHealth && h != health {
			condition = "unhealthy"
		}
	}
	return overall + ":" + condition
}

// Match Service::containerStatus and ContainerStatusAggregator::aggregateFromStrings.
func serviceStatus(parts []string) string {
	if len(parts) == 0 {
		return "unknown:unknown:excluded"
	}
	excludedOnly := !slices.ContainsFunc(parts, func(s string) bool { return !strings.Contains(s, ":excluded") })
	var running, unhealthy, unknown, warming, exited, starting, paused, dead bool
	for _, part := range parts {
		s, _, excluded := strings.Cut(part, ":excluded")
		if excluded != excludedOnly {
			continue
		}
		switch {
		case strings.Contains(s, "degraded"), strings.Contains(s, "restarting"):
			return withExclusion("degraded:unhealthy", excludedOnly)
		case strings.Contains(s, "running"):
			running = true
			unhealthy = unhealthy || strings.Contains(s, "unhealthy")
			warming = warming || strings.Contains(s, "starting")
			unknown = unknown || strings.Contains(s, "unknown")
		case strings.Contains(s, "exited"):
			exited = true
		case strings.Contains(s, "created"), strings.Contains(s, "starting"):
			starting = true
		case strings.Contains(s, "paused"):
			paused = true
		case strings.Contains(s, "dead"), strings.Contains(s, "removing"):
			dead = true
		}
	}
	status := "exited"
	switch {
	case running && exited:
		status = "degraded:unhealthy"
	case running && starting:
		status = "starting:unknown"
	case running && unhealthy:
		status = "running:unhealthy"
	case running && warming:
		status = "running:starting"
	case running && unknown:
		status = "running:unknown"
	case running:
		status = "running:healthy"
	case dead:
		status = "degraded:unhealthy"
	case paused:
		status = "paused:unknown"
	case starting:
		status = "starting:unknown"
	}
	return withExclusion(status, excludedOnly)
}

func withExclusion(status string, excluded bool) string {
	if excluded && status != "exited" {
		return status + ":excluded"
	}
	return status
}
