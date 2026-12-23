// Package apiservers reads team-owned servers from the shared PostgreSQL schema.
package apiservers

import (
	"context"
	"database/sql"
	"encoding/json"

	"app/internal/access"
)

// Explicit projections keep new database columns private until reviewed.
// PostgreSQL returns plain timestamps for uncast Eloquent attributes and UTC
// dates for the fields cast to datetime.
const summary = `s.id,s.uuid,s.name,s.description,
 regexp_replace(s.ip,'[^0-9a-zA-Z.:%-]','','g') AS ip,
 regexp_replace(s."user",'[^A-Za-z0-9._-]','','g') AS "user",s.port,(s.id=0) AS is_coolify_host`

const detail = summary + `,s.team_id,s.private_key_id,s.proxy,s.unreachable_count,
 s.high_disk_usage_notification_sent,s.log_drain_notification_sent,s.swarm_cluster,
 s.deleted_at,s.ip_previous,s.hetzner_server_id,s.cloud_provider_token_id,s.hetzner_server_status,
 s.is_validating,s.detected_traefik_version,s.traefik_outdated_info,s.server_metadata,
 s.vultr_instance_id,s.vultr_instance_status,s.digitalocean_droplet_id,s.digitalocean_droplet_status,
 s.hostinger_virtual_machine_id,s.hostinger_virtual_machine_status,s.canvas_position,
 to_char(s.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(s.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at,
 to_char(s.sentinel_updated_at,'YYYY-MM-DD HH24:MI:SS') AS sentinel_updated_at,
 to_char(s.sentinel_waiting_since,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS sentinel_waiting_since`

const settingColumns = `t.id,t.is_swarm_manager,t.is_jump_server,t.is_build_server,t.is_reachable,t.is_usable,
 t.server_id,t.wildcard_domain,t.is_cloudflare_tunnel,t.is_swarm_worker,t.concurrent_builds,t.dynamic_timeout,
 t.force_disabled,t.is_metrics_enabled,t.generate_exact_labels,t.force_docker_cleanup,t.docker_cleanup_frequency,
 t.docker_cleanup_threshold,t.server_timezone,t.delete_unused_volumes,t.delete_unused_networks,t.is_sentinel_enabled,
 t.sentinel_metrics_refresh_rate_seconds,t.sentinel_metrics_history_days,t.sentinel_push_interval_seconds,
 t.server_disk_usage_notification_threshold,t.is_sentinel_debug_enabled,t.server_disk_usage_check_frequency,
 t.is_terminal_enabled,t.deployment_queue_limit,t.disable_application_image_retention,t.connection_timeout,
 t.is_traffic_analytics_enabled,t.traffic_topn,t.traffic_sample_threshold,t.traffic_retention_1h_days,
 t.traffic_retention_1d_days,t.is_geoip_enabled,t.geoip_refresh_days,t.docker_version,t.compose_version,
 t.backup_compression_cpu_percentage,t.server_role,t.server_disk_usage_notification_interval_hours,t.traffic_ip_mode,
 t.cloudflare_tunnel_id,t.cloudflare_tunnel_account_id,t.cloudflare_tunnel_integration_token_id,
 t.traefik_certificate_resolver,t.patch_check_frequency,t.is_auto_security_updates_enabled,t.auto_security_updates_time,
 t.is_image_scan_enabled,t.image_candidate_scans_today,t.auto_security_updates_last_run,t.ssh_host_key,
 t.ssh_host_key_source,t.ssh_host_key_pending,t.is_ssh_host_key_check_disabled,t.is_ssh_host_key_check_enforced,
 t.image_scan_memory_mb,t.image_scan_syft_timeout,t.image_scan_grype_timeout,t.image_scan_cpus::float8 AS image_scan_cpus,
 t.logdrain_type,t.is_container_log_archive_enabled,t.public_ipv4,t.public_ipv6,t.is_sentinel_pull_enabled,
 t.log_archive_max_file_mb,t.log_archive_max_total_mb,t.log_archive_retention_days,t.image_rescan_days,
 t.is_build_server_sentinel_enabled,
 to_char(t.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(t.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at,
 to_char(t.docker_version_checked_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS docker_version_checked_at,
 to_char(t.compose_version_checked_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS compose_version_checked_at,
 to_char(t.patch_checked_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS patch_checked_at,
 to_char(t.image_candidate_scans_date,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS image_candidate_scans_date,
 to_char(t.ssh_host_key_trusted_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS ssh_host_key_trusted_at`

type object = map[string]any

func projection(p access.Principal, list, nested bool) string {
	server, settings := detail, settingColumns
	if list {
		server = summary
	} else if !nested {
		server += `,EXISTS (SELECT 1 FROM notification_throttles n WHERE n.notifiable_id=s.id AND n.notifiable_type='App\Models\Server' AND n.notification='App\Notifications\Server\Unreachable') AS unreachable_notification_sent`
	}
	if !nested || p.ServerSensitive {
		settings += `,t.logdrain_config`
	}
	if p.ServerSensitive {
		if !list {
			server += `,s.validation_logs`
		}
		settings += `,t.sentinel_token,t.sentinel_custom_url`
		if !nested {
			settings += `,t.patch_check_result,t.patch_check_error`
		}
	}
	return serverQuery(server, settings)
}

func serverQuery(server, settings string) string {
	return `SELECT row_to_json(server_data),row_to_json(settings_data)
 FROM servers s JOIN server_settings t ON t.server_id=s.id
 CROSS JOIN LATERAL (SELECT ` + server + `) server_data
 CROSS JOIN LATERAL (SELECT ` + settings + `) settings_data
 WHERE s.team_id=$1 AND s.deleted_at IS NULL`
}

func read(row interface{ Scan(...any) error }, p access.Principal, list, nested bool) (object, error) {
	var rawServer, rawSettings []byte
	if err := row.Scan(&rawServer, &rawSettings); err != nil {
		return nil, err
	}
	var server, settings object
	if err := json.Unmarshal(rawServer, &server); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(rawSettings, &settings); err != nil {
		return nil, err
	}
	if !list {
		for _, field := range []string{"proxy", "server_metadata", "canvas_position", "traefik_outdated_info"} {
			if raw, ok := server[field].(string); ok {
				var value any
				if err := json.Unmarshal([]byte(raw), &value); err != nil {
					return nil, err
				}
				server[field] = value
			}
		}
		proxy, _ := server["proxy"].(object)
		if proxy == nil {
			proxy = object{}
		}
		if proxy["redirect_enabled"] == nil {
			proxy["redirect_enabled"] = true
		}
		server["proxy"] = proxy
	} else {
		server["proxy"] = object{"redirect_enabled": true}
		server["is_reachable"] = settings["is_reachable"]
		server["is_usable"] = settings["is_usable"]
	}
	if err := prepareSettings(settings, p.ServerSensitive, nested); err != nil {
		return nil, err
	}
	if !nested {
		delete(server, "id")
	}
	server["settings"] = settings
	if !p.ServerSensitive {
		redact(server)
	}
	return server, nil
}

// Nested returns the Laravel relationship shape for resource payloads. Scope
// even the numeric foreign key to the same team as the authenticated caller.
func Nested(ctx context.Context, db *sql.DB, p access.Principal, serverID int64) (map[string]any, error) {
	row := db.QueryRowContext(ctx, projection(p, false, true)+` AND s.id=$2`, p.TeamID, serverID)
	return read(row, p, false, true)
}

// NestedPublicSettings mirrors environment detail. The resource can expose
// the server's validation logs without exposing hidden server settings.
func NestedPublicSettings(ctx context.Context, db *sql.DB, p access.Principal, serverID int64) (map[string]any, error) {
	if !p.ServerSensitive {
		return Nested(ctx, db, p, serverID)
	}
	query := serverQuery(detail+",s.validation_logs", settingColumns)
	return read(db.QueryRowContext(ctx, query+` AND s.id=$2`, p.TeamID, serverID), p, false, true)
}

func listServers(ctx context.Context, db *sql.DB, p access.Principal) ([]object, error) {
	rows, err := db.QueryContext(ctx, projection(p, true, false)+` ORDER BY s.id`, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []object{}
	for rows.Next() {
		server, err := read(rows, p, true, false)
		if err != nil {
			return nil, err
		}
		if p.CanAccessServer(server["uuid"].(string)) {
			items = append(items, server)
		}
	}
	return items, rows.Err()
}

// Match removeServerProxySecretsFromApiPayload at every depth, including
// nested servers carried in metadata.
func redact(value any) {
	switch node := value.(type) {
	case []any:
		for _, item := range node {
			redact(item)
		}
	case object:
		if proxy, ok := node["proxy"].(object); ok {
			delete(proxy, "last_saved_proxy_configuration")
			delete(node, "validation_logs")
			if len(proxy) == 0 {
				node["proxy"] = []any{}
			}
		}
		meta, _ := node["server_metadata"].(object)
		if migration, ok := meta["migration"].(object); ok {
			delete(migration, "log")
			delete(migration, "error")
			if len(migration) == 0 {
				meta["migration"] = []any{}
			}
		}
		for _, item := range node {
			redact(item)
		}
	}
}
