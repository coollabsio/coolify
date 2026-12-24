package apiservers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"app/internal/access"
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
			var server object
			server, err = read(db.QueryRowContext(ctx, projection(p, false, false)+" AND s.uuid=$2", p.TeamID, uuid), p, false, false)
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
		result = object{"message": "Server not found."}
	case errors.Is(err, errAppNotFound):
		w.WriteHeader(404)
		result = object{"message": "Application not found."}
	case errors.Is(err, errForbidden):
		effects.AuditPolicyDenied(r, db, cloud, &p)
		w.WriteHeader(403)
		result = object{"message": "You are not authorized to perform this action.", "error": "Unauthorized"}
	case err != nil:
		w.WriteHeader(500)
		result = object{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(result)
}

var errForbidden = errors.New("server role required")

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Setting is the reply of a settings route of one server, for the write routes that show it too.
// action is the last part of the path, for example "sentinel".
func Setting(ctx context.Context, tx *sql.Tx, p access.Principal, effects *access.Effects, uuid, action string) (map[string]any, error) {
	return setting(ctx, tx, p, effects, uuid, action)
}

// Resolve the team and server before the per-operation policy check.
func setting(ctx context.Context, db querier, p access.Principal, effects *access.Effects, uuid, action string) (object, error) {
	var fields string
	switch action {
	case "docker-cleanup":
		fields = `t.docker_cleanup_frequency,t.docker_cleanup_threshold,t.force_docker_cleanup,
    t.delete_unused_volumes,t.delete_unused_networks,t.disable_application_image_retention`
	case "log-drains":
		fields = `t.logdrain_type,t.logdrain_config`
	case "cloudflare-tunnel":
		fields = `t.is_cloudflare_tunnel,regexp_replace(s.ip,'[^0-9a-zA-Z.:%-]','','g') AS ip,s.ip_previous`
	case "sentinel":
		fields = `(NOT (COALESCE(t.server_role='build',t.is_build_server) AND NOT t.is_build_server_sentinel_enabled)
     AND NOT (t.is_swarm_manager OR t.is_swarm_worker OR t.force_disabled)
     AND COALESCE(s.server_metadata::jsonb #>> '{transfer,status}','')<>'transferred') AS is_sentinel_enabled,
     t.is_build_server_sentinel_enabled,t.is_metrics_enabled,t.is_sentinel_debug_enabled,
     t.sentinel_metrics_refresh_rate_seconds,t.sentinel_metrics_history_days,t.sentinel_push_interval_seconds,
     t.is_sentinel_pull_enabled,to_char(s.sentinel_updated_at,'YYYY-MM-DD HH24:MI:SS') AS sentinel_updated_at,
     t.traffic_topn,t.traffic_sample_threshold,t.traffic_retention_1h_days,t.traffic_retention_1d_days,
     t.is_geoip_enabled,t.geoip_refresh_days,COALESCE(t.traffic_ip_mode,'full') AS traffic_ip_mode,
     t.is_container_log_archive_enabled,t.log_archive_max_file_mb,t.log_archive_max_total_mb,t.log_archive_retention_days`
		if p.ServerSensitive {
			fields += `,t.sentinel_token,t.sentinel_custom_url,t.geoip_maxmind_license_key`
		}
	case "image-scanning":
		fields = `t.is_image_scan_enabled,t.image_scan_memory_mb,t.image_scan_syft_timeout,t.image_scan_grype_timeout,
    t.image_scan_cpus::float8 AS image_scan_cpus,t.image_rescan_days`
	default:
		return nil, sql.ErrNoRows
	}
	var raw []byte
	var id int64
	err := db.QueryRowContext(ctx, `SELECT s.id,row_to_json(payload) FROM servers s
 JOIN server_settings t ON t.server_id=s.id CROSS JOIN LATERAL (SELECT `+fields+`) payload
 WHERE s.team_id=$1 AND s.uuid=$2 AND s.deleted_at IS NULL`, p.TeamID, uuid).Scan(&id, &raw)
	if err != nil {
		return nil, err
	}
	var payload object
	if err = json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	switch action {
	case "docker-cleanup":
		if cron, ok := cronNames[strings.TrimPrefix(payload["docker_cleanup_frequency"].(string), "@")]; ok {
			payload["docker_cleanup_frequency"] = cron
		}
	case "image-scanning":
		if !p.Admin {
			return nil, errForbidden
		}
		err = scannerState(ctx, effects, id, payload)
	case "log-drains", "sentinel":
		if err = decryptSettings(payload); err != nil {
			return nil, err
		}
		if action == "log-drains" {
			return logDrains(payload, p.ServerSensitive), nil
		}
	}
	return payload, err
}
