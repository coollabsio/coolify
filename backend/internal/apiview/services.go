package apiview

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"app/internal/access"
	"app/internal/redaction"
	"app/internal/resourcestatus"
)

type ServiceItem = map[string]any

type ServiceFilters struct {
	Project, Environment, Name, Server, Status string
	Limit, Offset                              int64
}

type ServiceRecord struct {
	ID, projectID              int64
	server                     sql.NullInt64
	UUID, Project, Environment string
	starting                   bool
	data                       ServiceItem
}

// Keep the server filter separate from the service's own server. A service
// can reach the selected server through either type of Docker destination.
const servicesSQL = `SELECT c.id,p.id,c.uuid,c.server_id,p.uuid,e.uuid,row_to_json(data),
 COALESCE((SELECT properties->>'status' IN ('queued','in_progress') AND
  COALESCE(updated_at,created_at) > (CURRENT_TIMESTAMP AT TIME ZONE 'UTC') -
  CASE WHEN properties->>'status'='queued' THEN interval '600 seconds' ELSE interval '900 seconds' END
  FROM activity_log WHERE properties->>'type_uuid'=c.uuid ORDER BY created_at DESC LIMIT 1), false)
 FROM services c JOIN environments e ON e.id=c.environment_id JOIN projects p ON p.id=e.project_id
 CROSS JOIN LATERAL (SELECT c.id,c.uuid,c.name,c.environment_id,c.server_id,c.description,c.destination_type,
 c.destination_id,c.deleted_at,c.connect_to_docker_network,c.config_hash,c.service_type,c.is_container_label_escape_enabled,
 c.compose_parsing_version,c.template_reference_hash,c.template_dismissed_hash,c.redact_all_env_values_in_logs,
 c.is_maintenance_enabled,c.maintenance_page,c.include_coolify_default_variables,c.config_key,c.config_meta,` + ServiceDates + `) data
 WHERE p.team_id=$1 AND c.deleted_at IS NULL AND ($2='' OR c.uuid=$2)
 AND ($3='' OR p.uuid=$3) AND ($4='' OR e.uuid=$4)
 AND ($5='' OR strpos(lower(c.name), lower($5))>0)
 AND ($6='' OR EXISTS (
 SELECT 1 FROM servers s WHERE s.team_id=$1 AND s.uuid=$6 AND s.deleted_at IS NULL
 AND (s.id=c.server_id OR (c.destination_type='App\Models\StandaloneDocker' AND c.destination_id IN (
 SELECT id FROM standalone_dockers WHERE server_id=s.id)) OR (c.destination_type='App\Models\SwarmDocker'
 AND c.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=s.id)))))
 ORDER BY c.name,c.id`

func ListServices(ctx context.Context, db *sql.DB, p access.Principal, uuid string, q ServiceFilters) ([]ServiceRecord, error) {
	rows, err := db.QueryContext(ctx, servicesSQL, p.TeamID, uuid, q.Project, q.Environment, q.Name, q.Server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var services []ServiceRecord
	for rows.Next() {
		var s ServiceRecord
		var raw []byte
		if err := rows.Scan(&s.ID, &s.projectID, &s.UUID, &s.server, &s.Project, &s.Environment, &raw, &s.starting); err != nil {
			return nil, err
		}
		if !p.CanReadResource(s.Project, s.Environment, s.UUID) {
			continue
		}
		s.data, err = DecodeServiceItem(raw)
		if err != nil {
			return nil, err
		}
		if value, ok := s.data["config_meta"].(string); ok {
			var cfg any
			if err := json.Unmarshal([]byte(value), &cfg); err != nil {
				return nil, err
			}
			s.data["config_meta"] = cfg
		}
		services = append(services, s)
	}
	return services, rows.Err()
}

func combinedServiceStatus(starting bool, applications, databases []ServiceItem) string {
	if starting {
		return "starting:unhealthy"
	}
	parts := []string{}
	for _, group := range [][]ServiceItem{applications, databases} {
		for _, c := range group {
			if c["is_removed_from_compose"] == true {
				continue
			}
			state, _ := c["status"].(string)
			if c["exclude_from_status"] == true {
				state += ":excluded"
			}
			parts = append(parts, state)
		}
	}
	return resourcestatus.ServiceStatus(parts)
}

func serviceServerFunctional(server ServiceItem) bool {
	settings, _ := server["settings"].(ServiceItem)
	ip, _ := server["ip"].(string)
	return settings["is_reachable"] == true && settings["is_usable"] == true && settings["force_disabled"] == false &&
		strings.TrimSpace(ip) != "" && ip != "1.2.3.4" && ip != "0.0.0.0" && ip != "::"
}

func (s ServiceRecord) destination(ctx context.Context, db *sql.DB, p access.Principal) (ServiceItem, error) {
	table := ""
	switch s.data["destination_type"] {
	case `App\Models\StandaloneDocker`:
		table = "standalone_dockers"
	case `App\Models\SwarmDocker`:
		table = "swarm_dockers"
	default:
		return nil, nil
	}
	var raw []byte
	var server int64
	err := db.QueryRowContext(ctx, `SELECT row_to_json(item), c.server_id FROM `+table+` c
 JOIN servers srv ON srv.id=c.server_id AND srv.team_id=$1 AND srv.deleted_at IS NULL
 CROSS JOIN LATERAL (SELECT c.id,c.name,c.uuid,c.network,c.server_id,`+ServiceDates+`) item WHERE c.id=$2`,
		p.TeamID, s.data["destination_id"]).Scan(&raw, &server)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item, err := DecodeServiceItem(raw)
	if err != nil {
		return nil, err
	}
	item["server"], err = NestedServer(ctx, db, p, server)
	return item, err
}

func (s ServiceRecord) compose(ctx context.Context, db *sql.DB, p access.Principal) error {
	var raw, generated *string
	err := db.QueryRowContext(ctx, `SELECT docker_compose_raw,docker_compose FROM services WHERE id=$1`, s.ID).Scan(&raw, &generated)
	if err != nil {
		return err
	}
	if generated != nil && *generated != "" {
		secrets, err := redaction.Load(ctx, db, "Service", s.ID)
		if err != nil {
			return err
		}
		if generated, err = secrets.Compose(p, generated); err != nil {
			return err
		}
	}
	s.data["docker_compose_raw"], s.data["docker_compose"] = raw, generated
	return nil
}

// EnvironmentServices includes the numeric id but does not eager-load destination settings.
func EnvironmentServices(ctx context.Context, db *sql.DB, p access.Principal, environmentUUID string) ([]ServiceItem, error) {
	if environmentUUID == "" {
		return nil, sql.ErrNoRows
	}
	services, err := ListServices(ctx, db, p, "", ServiceFilters{Environment: environmentUUID})
	if err != nil {
		return nil, err
	}
	out, _, err := HydrateServices(ctx, db, p, services, ServiceFilters{}, true)
	return out, err
}

func HydrateServices(ctx context.Context, db *sql.DB, p access.Principal, services []ServiceRecord, q ServiceFilters, nested bool) ([]ServiceItem, int, error) {
	out := []ServiceItem{}
	if len(services) == 0 {
		return out, 0, nil
	}
	ids := make([]int64, len(services))
	for i, s := range services {
		ids[i] = s.ID
	}
	apps, err := LoadServiceChildren(ctx, db, p.TeamID, ids, true)
	if err != nil {
		return nil, 0, err
	}
	databases, err := LoadServiceChildren(ctx, db, p.TeamID, ids, false)
	if err != nil {
		return nil, 0, err
	}
	servers := map[int64]ServiceItem{}
	total := 0
	for _, s := range services {
		a, d := apps[s.ID], databases[s.ID]
		if a == nil {
			a = []ServiceItem{}
		}
		if d == nil {
			d = []ServiceItem{}
		}
		state := combinedServiceStatus(s.starting, a, d)
		if !strings.Contains(strings.ToLower(state), q.Status) {
			continue
		}
		total++
		if int64(total) <= q.Offset || (q.Limit > 0 && int64(len(out)) >= q.Limit) {
			continue
		}
		item := s.data
		item["status"], item["applications"], item["databases"] = state, a, d
		if !nested {
			delete(item, "id")
		}
		var server ServiceItem
		if s.server.Valid {
			var cached bool
			server, cached = servers[s.server.Int64]
			if !cached {
				// The top-level server never makes hidden settings visible.
				server, err = NestedServerPublicSettings(ctx, db, p, s.server.Int64)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return nil, 0, err
				}
				servers[s.server.Int64] = server
			}
		}
		item["server"], item["server_status"] = server, serviceServerFunctional(server)
		if (nested && p.Sensitive) || (!nested && p.CanReadResourceSecrets(s.Project, s.Environment, s.UUID)) {
			if err := s.compose(ctx, db, p); err != nil {
				return nil, 0, err
			}
			if !nested && p.ServerSensitive {
				item["destination"], err = s.destination(ctx, db, p)
				if err != nil {
					return nil, 0, err
				}
			}
		}
		out = append(out, item)
	}
	return out, total, nil
}
