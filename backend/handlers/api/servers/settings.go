// Package servers ports the write routes that operate the services on a
// server: the proxy, Sentinel, log drains, the tunnel, cleanup and registries.
package servers

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"app/internal/access"
	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/serverstate"
)

func find(c *apiwrite.Call) (*apiwrite.Resource, error) {
	server, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	return server, c.Authorize("update", server)
}

// open reads the body and then the server with its settings, in the order of the PHP controllers.
func open(c *apiwrite.Call) (in apiwrite.Input, server *apiwrite.Resource, settings *apiwrite.Record, err error) {
	if in, err = c.Body(); err != nil {
		return
	}
	if server, err = find(c); err != nil {
		return
	}
	settings, err = c.ServerSettings(server.ID())
	return
}

func auditContext(c *apiwrite.Call, server *apiwrite.Resource, more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name")}, more...)...)
}

// changed is array_intersect($allowed, array_keys($request->all())).
func changed(in apiwrite.Input, allowed []string) []string {
	out := []string{}
	for _, field := range allowed {
		if in.Has(field) {
			out = append(out, field)
		}
	}
	return out
}

func fill(settings *apiwrite.Record, in apiwrite.Input, allowed []string) error {
	for _, field := range allowed {
		if in.Has(field) {
			if err := settings.Set(field, in.Get(field)); err != nil {
				return err
			}
		}
	}
	return nil
}

// show gives the same fields as the GET route.
func show(c *apiwrite.Call, server *apiwrite.Resource, action string) (*apiwrite.Map, error) {
	var payload any
	var err error
	if action == "proxy" {
		payload, err = ProxySettings(c.Ctx, c.Tx, c.P, server.UUID())
	} else {
		payload, err = Setting(c.Ctx, c.Tx, c.P, c.Effects, server.UUID(), action)
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	value, err := apiwrite.Decode(raw)
	fields, _ := value.(*apiwrite.Map)
	return fields, err
}

func reply(c *apiwrite.Call, server *apiwrite.Resource, action string) (*apiwrite.Response, error) {
	fields, err := show(c, server, action)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, fields)
}

// functional is $server->isFunctional().
func functional(c *apiwrite.Call, server *apiwrite.Resource) (*serverstate.Server, bool, error) {
	state, err := serverstate.Load(c.Ctx, c.Tx, server.ID())
	if err != nil {
		return nil, false, err
	}
	return state, (&serverstate.Env{}).Functional(state), nil
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Setting is the reply of a settings route of one server, for the write routes that show it too.
// action is the last part of the path, for example "sentinel".
func Setting(ctx context.Context, tx *sql.Tx, p access.Principal, effects *access.Effects, uuid, action string) (map[string]any, error) {
	return setting(ctx, tx, p, effects, uuid, action)
}

// Resolve the team and server before the per-operation policy check.
func setting(ctx context.Context, db querier, p access.Principal, effects *access.Effects, uuid, action string) (apiview.ServerObject, error) {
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
	var payload apiview.ServerObject
	if err = json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	switch action {
	case "docker-cleanup":
		if cron, ok := apiview.ServerCronNames[strings.TrimPrefix(payload["docker_cleanup_frequency"].(string), "@")]; ok {
			payload["docker_cleanup_frequency"] = cron
		}
	case "image-scanning":
		if !p.Admin {
			return nil, errForbidden
		}
		err = scannerState(ctx, effects, id, payload)
	case "log-drains", "sentinel":
		if err = apiview.DecryptServerSettings(payload); err != nil {
			return nil, err
		}
		if action == "log-drains" {
			return apiview.ServerLogDrains(payload, p.ServerSensitive), nil
		}
	}
	return payload, err
}
