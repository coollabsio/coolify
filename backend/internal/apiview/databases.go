// Package apiview reads the ten standalone database models owned by a team.
package apiview

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"app/internal/access"
)

// Only expose columns listed here. New columns can hold secrets and may require
// additional grants. The SQL identifiers are fixed and never come from the API.
const databaseColumns = `uuid,name,description,image,status,started_at,destination_type,destination_id,environment_id,
created_at,updated_at,deleted_at,config_hash,is_public,is_log_drain_enabled,last_online_at,
restart_count,last_restart_at,last_restart_type,limits_memory,limits_memory_swap,limits_memory_swappiness,
limits_memory_reservation,limits_cpus,limits_cpuset,limits_cpu_shares,health_check_enabled,
health_check_interval,health_check_timeout,health_check_retries,health_check_start_period,
redact_all_env_values_in_logs,include_coolify_default_variables`
const databasePortColumns = "ports_mappings,public_port,public_port_timeout,"
const databaseDefaultColumns = databasePortColumns + "is_include_timestamps,config_key,enable_ssl"

type databaseEngine struct{ name, table, model, columns, secrets string }

var databaseEngines = []databaseEngine{
	{"postgresql", "standalone_postgresqls", "StandalonePostgresql", databaseDefaultColumns + ",postgres_user,postgres_db,postgres_initdb_args,postgres_host_auth_method,ssl_mode", "postgres_password,init_scripts,postgres_conf"},
	{"redis", "standalone_redis", "StandaloneRedis", databaseDefaultColumns, "redis_conf"},
	{"mongodb", "standalone_mongodbs", "StandaloneMongodb", databaseDefaultColumns + ",mongo_initdb_database,mongo_initdb_root_username,ssl_mode", "mongo_conf,mongo_initdb_root_password"},
	{"mysql", "standalone_mysqls", "StandaloneMysql", databaseDefaultColumns + ",mysql_database,mysql_user,ssl_mode", "mysql_root_password,mysql_password,mysql_conf"},
	{"mariadb", "standalone_mariadbs", "StandaloneMariadb", databasePortColumns + "config_key,enable_ssl,mariadb_database,mariadb_user", "mariadb_root_password,mariadb_password,mariadb_conf"},
	{"keydb", "standalone_keydbs", "StandaloneKeydb", databaseDefaultColumns, "keydb_password,keydb_conf"},
	{"dragonfly", "standalone_dragonflies", "StandaloneDragonfly", databaseDefaultColumns, "dragonfly_password"},
	{"clickhouse", "standalone_clickhouses", "StandaloneClickhouse", databasePortColumns + "config_key,is_include_timestamps,clickhouse_admin_user,clickhouse_db", "clickhouse_admin_password"},
	{"influxdb", "standalone_influxdbs", "StandaloneInfluxdb", databasePortColumns + "is_include_timestamps,influxdb_admin_user,influxdb_bucket,influxdb_org", "influxdb_admin_password,influxdb_admin_token"},
	{"sqlite", "standalone_sqlites", "StandaloneSqlite", "config_key,is_include_timestamps,sqlite_databases", ""},
}

type DatabaseRecord struct {
	ID, server, projectID      int64
	engine                     databaseEngine
	Project, Environment, UUID string
	data, dest                 map[string]any
	Sensitive                  bool
}

type DatabaseFilters struct {
	UUID, Project, Environment, Server, Status, Name string
	environmentID                                    *int64
}

func QueryDatabases(ctx context.Context, db *sql.DB, p access.Principal, f DatabaseFilters) ([]DatabaseRecord, error) {
	parts := make([]string, 0, len(databaseEngines))
	for i, e := range databaseEngines {
		// ProjectController only includes the first five standalone engines.
		if f.environmentID != nil && i >= 5 {
			break
		}
		fields := databaseColumns + "," + e.columns
		if p.HasAbility("read:sensitive") {
			fields += ",custom_docker_run_options"
			if e.name == "redis" || e.name == "dragonfly" || e.name == "keydb" {
				fields += ",legacy_password_quoting"
			}
			if e.secrets != "" {
				fields += "," + e.secrets
			}
		}
		part := "SELECT '" + e.name + "' AS engine, d.id,d.name,d.uuid,d.environment_id,d.destination_id,d.destination_type,d.status,to_jsonb(d)-'id' AS data FROM (SELECT id," + fields + " FROM " + e.table + " WHERE deleted_at IS NULL"
		if e.name == "postgresql" {
			part += " AND id<>0"
		}
		parts = append(parts, part+") d")
	}
	rows, err := db.QueryContext(ctx, `
 WITH resources AS (`+strings.Join(parts, " UNION ALL ")+`),
 destinations AS (
 SELECT 'App\Models\StandaloneDocker' AS kind,id,uuid,name,server_id,network,created_at,updated_at FROM standalone_dockers
 UNION ALL SELECT 'App\Models\SwarmDocker',id,uuid,name,server_id,network,created_at,updated_at FROM swarm_dockers
 )
 SELECT r.id,p.id,r.engine,r.uuid,p.uuid,e.uuid,r.data,
 CASE WHEN s.id IS NOT NULL THEN to_jsonb(d)-'kind' END,COALESCE(s.id,0)::bigint
 FROM resources r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN destinations d ON d.id=r.destination_id AND d.kind=r.destination_type
 LEFT JOIN servers s ON s.id=d.server_id AND s.team_id=p.team_id AND s.deleted_at IS NULL
 WHERE p.team_id=$1 AND ($2='' OR r.uuid=$2) AND ($3='' OR p.uuid=$3) AND ($4='' OR e.uuid=$4)
 AND ($5='' OR s.uuid=$5) AND ($6='' OR strpos(lower(r.status),lower($6))>0)
 AND ($7='' OR strpos(lower(r.name),lower($7))>0) AND ($8::bigint IS NULL OR e.id=$8)
 ORDER BY r.name,r.uuid`, p.TeamID, f.UUID, f.Project, f.Environment, f.Server, f.Status, f.Name, f.environmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DatabaseRecord
	for rows.Next() {
		var rec DatabaseRecord
		var kind string
		var raw, dest []byte
		if err := rows.Scan(&rec.ID, &rec.projectID, &kind, &rec.UUID, &rec.Project, &rec.Environment, &raw, &dest, &rec.server); err != nil {
			return nil, err
		}
		if !p.CanReadResource(rec.Project, rec.Environment, rec.UUID) {
			continue
		}
		for _, eng := range databaseEngines {
			if eng.name == kind {
				rec.engine = eng
				break
			}
		}
		rec.Sensitive = p.CanReadResourceSecrets(rec.Project, rec.Environment, rec.UUID)
		if err := decodeDatabase(raw, &rec.data); err != nil {
			return nil, err
		}
		if dest != nil {
			if err := decodeDatabase(dest, &rec.dest); err != nil {
				return nil, err
			}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func decodeDatabase(raw []byte, out *map[string]any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return err
	}
	for _, k := range []string{"created_at", "updated_at", "last_restart_at"} {
		if raw, ok := (*out)[k].(string); ok {
			(*out)[k] = databaseTimestamp(raw)
		}
	}
	for _, k := range []string{"last_online_at", "started_at"} {
		if raw, ok := (*out)[k].(string); ok {
			(*out)[k] = strings.Replace(raw, "T", " ", 1)
		}
	}
	return nil
}

func (rec DatabaseRecord) Payload(ctx context.Context, db *sql.DB, p access.Principal, nested bool, servers map[int64]map[string]any) (map[string]any, error) {
	d := rec.data
	d["database_type"] = "standalone-" + rec.engine.name
	d["status"] = databaseStatus(databaseText(d, "status"))
	d["server_status"] = false
	d["destination"] = rec.dest
	if rec.dest != nil {
		server, ok := servers[rec.server]
		if !ok {
			var err error
			load := NestedServer
			if nested {
				load = NestedServerPublicSettings
			}
			server, err = load(ctx, db, p, rec.server)
			if err != nil {
				return nil, err
			}
			servers[rec.server] = server
		}
		rec.dest["server"] = server
		settings, _ := server["settings"].(map[string]any)
		ip := strings.TrimSpace(databaseText(server, "ip"))
		d["server_status"] = settings["is_reachable"] == true && settings["is_usable"] == true && settings["force_disabled"] == false && ip != "" && ip != "1.2.3.4" && ip != "0.0.0.0" && ip != "::"
	}
	if nested {
		d["id"] = rec.ID
		rec.Sensitive = p.Sensitive
	}
	if rec.Sensitive {
		if err := rec.reveal(ctx, db, p); err != nil {
			return nil, err
		}
		if !nested {
			delete(d, "legacy_password_quoting")
		}
	} else {
		delete(d, "custom_docker_run_options")
		delete(d, "legacy_password_quoting")
		for _, key := range strings.Split(rec.engine.secrets, ",") {
			delete(d, key)
		}
	}
	return d, nil
}

func EnvironmentDatabases(ctx context.Context, db *sql.DB, p access.Principal, environmentID int64) ([]map[string]any, error) {
	records, err := QueryDatabases(ctx, db, p, DatabaseFilters{environmentID: &environmentID})
	if err != nil {
		return nil, err
	}
	servers := map[int64]map[string]any{}
	result := []map[string]any{}
	for _, rec := range records {
		d, err := rec.Payload(ctx, db, p, true, servers)
		if err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, nil
}

func (rec DatabaseRecord) Morph() string { return `App\Models\` + rec.engine.model }
