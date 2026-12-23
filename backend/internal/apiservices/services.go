// Package apiservices reads services and their nested resources on PostgreSQL.
package apiservices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/apiservers"
	"app/internal/metadata"
)

type service struct {
	id, projectID              int64
	server                     sql.NullInt64
	uuid, project, environment string
	starting                   bool
	data                       object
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
 c.is_maintenance_enabled,c.maintenance_page,c.include_coolify_default_variables,c.config_key,c.config_meta,` + dates + `) data
 WHERE p.team_id=$1 AND c.deleted_at IS NULL AND ($2='' OR c.uuid=$2)
 AND ($3='' OR p.uuid=$3) AND ($4='' OR e.uuid=$4)
 AND ($5='' OR strpos(lower(c.name), lower($5))>0)
 AND ($6='' OR EXISTS (
 SELECT 1 FROM servers s WHERE s.team_id=$1 AND s.uuid=$6 AND s.deleted_at IS NULL
 AND (s.id=c.server_id OR (c.destination_type='App\Models\StandaloneDocker' AND c.destination_id IN (
 SELECT id FROM standalone_dockers WHERE server_id=s.id)) OR (c.destination_type='App\Models\SwarmDocker'
 AND c.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=s.id)))))
 ORDER BY c.name,c.id`

func list(ctx context.Context, db *sql.DB, p access.Principal, uuid string, q filters) ([]service, error) {
	rows, err := db.QueryContext(ctx, servicesSQL, p.TeamID, uuid, q.project, q.environment, q.name, q.server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var services []service
	for rows.Next() {
		var s service
		var raw []byte
		if err := rows.Scan(&s.id, &s.projectID, &s.uuid, &s.server, &s.project, &s.environment, &raw, &s.starting); err != nil {
			return nil, err
		}
		if !p.CanReadResource(s.project, s.environment, s.uuid) {
			continue
		}
		s.data, err = decode(raw)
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

func status(starting bool, applications, databases []object) string {
	if starting {
		return "starting:unhealthy"
	}
	parts := []string{}
	for _, group := range [][]object{applications, databases} {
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
	return metadata.ServiceStatus(parts)
}

func functional(server object) bool {
	settings, _ := server["settings"].(object)
	ip, _ := server["ip"].(string)
	return settings["is_reachable"] == true && settings["is_usable"] == true && settings["force_disabled"] == false &&
		strings.TrimSpace(ip) != "" && ip != "1.2.3.4" && ip != "0.0.0.0" && ip != "::"
}

func (s service) destination(ctx context.Context, db *sql.DB, p access.Principal) (object, error) {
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
 CROSS JOIN LATERAL (SELECT c.id,c.name,c.uuid,c.network,c.server_id,`+dates+`) item WHERE c.id=$2`,
		p.TeamID, s.data["destination_id"]).Scan(&raw, &server)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item, err := decode(raw)
	if err != nil {
		return nil, err
	}
	item["server"], err = apiservers.Nested(ctx, db, p, server)
	return item, err
}

func (s service) compose(ctx context.Context, db *sql.DB, p access.Principal) error {
	// Fail closed on generated files that could contain a locked or shared value.
	// Full substitution-aware redaction is still owned by the PHP parser.
	var raw, generated *string
	err := db.QueryRowContext(ctx, `SELECT s.docker_compose_raw,
 CASE WHEN NOT EXISTS (SELECT 1 FROM environment_variables v WHERE v.resourceable_id=s.id
 AND v.resourceable_type='App\Models\Service' AND v.is_shown_once)
 AND NOT EXISTS (SELECT 1 FROM shared_environment_variables WHERE team_id=$1 AND (is_shown_once OR NOT $3::boolean))
 THEN s.docker_compose END FROM services s JOIN environments e ON e.id=s.environment_id
 JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND s.id=$2 AND s.deleted_at IS NULL`, p.TeamID, s.id, p.ServerSensitive).Scan(&raw, &generated)
	if err != nil {
		return err
	}
	s.data["docker_compose_raw"], s.data["docker_compose"] = raw, generated
	return nil
}

// Environment includes the numeric id but does not eager-load destination settings.
func Environment(ctx context.Context, db *sql.DB, p access.Principal, environmentUUID string) ([]object, error) {
	if environmentUUID == "" {
		return nil, sql.ErrNoRows
	}
	services, err := list(ctx, db, p, "", filters{environment: environmentUUID})
	if err != nil {
		return nil, err
	}
	out, _, err := hydrate(ctx, db, p, services, filters{}, true)
	return out, err
}

func hydrate(ctx context.Context, db *sql.DB, p access.Principal, services []service, q filters, nested bool) ([]object, int, error) {
	out := []object{}
	if len(services) == 0 {
		return out, 0, nil
	}
	ids := make([]int64, len(services))
	for i, s := range services {
		ids[i] = s.id
	}
	apps, err := loadChildren(ctx, db, p.TeamID, ids, true)
	if err != nil {
		return nil, 0, err
	}
	databases, err := loadChildren(ctx, db, p.TeamID, ids, false)
	if err != nil {
		return nil, 0, err
	}
	servers := map[int64]object{}
	total := 0
	for _, s := range services {
		a, d := apps[s.id], databases[s.id]
		if a == nil {
			a = []object{}
		}
		if d == nil {
			d = []object{}
		}
		state := status(s.starting, a, d)
		if !strings.Contains(strings.ToLower(state), q.status) {
			continue
		}
		total++
		if int64(total) <= q.offset || (q.limit > 0 && int64(len(out)) >= q.limit) {
			continue
		}
		item := s.data
		item["status"], item["applications"], item["databases"] = state, a, d
		if !nested {
			delete(item, "id")
		}
		var server object
		if s.server.Valid {
			var cached bool
			server, cached = servers[s.server.Int64]
			if !cached {
				// The top-level server never makes hidden settings visible.
				server, err = apiservers.NestedPublicSettings(ctx, db, p, s.server.Int64)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return nil, 0, err
				}
				servers[s.server.Int64] = server
			}
		}
		item["server"], item["server_status"] = server, functional(server)
		if (nested && p.Sensitive) || (!nested && p.CanReadResourceSecrets(s.project, s.environment, s.uuid)) {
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

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, endpoint string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	respond := func(code int, msg string) { w.WriteHeader(code); json.NewEncoder(w).Encode(object{"message": msg}) }
	failure := func() { respond(500, "Server Error") }
	ctx := r.Context()
	uuid := r.PathValue("uuid")
	var q filters
	if endpoint == "list" {
		var invalid map[string][]string
		q, invalid = validate(r.URL.RawQuery)
		if len(invalid) > 0 {
			w.WriteHeader(422)
			json.NewEncoder(w).Encode(object{"message": "Validation failed.", "errors": invalid})
			return
		}
	} else if uuid == "" || uuid == "0" {
		if endpoint == "service" {
			respond(404, "UUID is required.")
		} else {
			respond(404, "Service not found.")
		}
		return
	}
	services, err := list(ctx, db, p, uuid, q)
	if err != nil {
		failure()
		return
	}
	if endpoint == "import" {
		if len(services) == 0 {
			respond(404, "Service database not found.")
			return
		}
		var exists bool
		err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM service_databases WHERE service_id=$1 AND uuid=$2 AND application_id IS NULL AND deleted_at IS NULL)`, services[0].id, r.PathValue("database_uuid")).Scan(&exists)
		if err != nil {
			failure()
			return
		}
		if !exists {
			respond(404, "Service database not found.")
			return
		}
	}
	if endpoint != "list" && len(services) == 0 {
		respond(404, "Service not found.")
		return
	}
	switch endpoint {
	case "service", "list":
		out, total, err := hydrate(ctx, db, p, services, q, false)
		if err != nil {
			failure()
			return
		}
		if endpoint == "service" {
			json.NewEncoder(w).Encode(out[0])
			return
		}
		if q.limit > 0 {
			w.Header().Set("X-Total-Count", strconv.Itoa(total))
		}
		json.NewEncoder(w).Encode(out)
	case "activity", "import":
		item, err := activity(ctx, db, p.TeamID, services[0], r.PathValue("activity_id"), r.PathValue("database_uuid"))
		if errors.Is(err, sql.ErrNoRows) {
			if endpoint == "import" {
				respond(404, "Database import not found.")
			} else {
				respond(404, "Activity not found.")
			}
			return
		}
		if err != nil {
			failure()
			return
		}
		json.NewEncoder(w).Encode(item)
	case "storages":
		out, err := storages(ctx, db, p, services[0])
		if err != nil {
			failure()
			return
		}
		json.NewEncoder(w).Encode(out)
	case "applications", "databases":
		app := endpoint == "applications"
		items, err := loadChildren(ctx, db, p.TeamID, []int64{services[0].id}, app)
		if err != nil {
			failure()
			return
		}
		id, msg := r.PathValue("database_uuid"), "Service database not found."
		if app {
			id, msg = r.PathValue("app_uuid"), "Service application not found."
		}
		out := []object{}
		for _, c := range items[services[0].id] {
			delete(c, "id")
			if !app {
				delete(c, "service_id")
			}
			if id == "" {
				out = append(out, c)
			} else if c["uuid"] == id {
				json.NewEncoder(w).Encode(c)
				return
			}
		}
		if id != "" {
			respond(404, msg)
			return
		}
		json.NewEncoder(w).Encode(out)
	}
}
