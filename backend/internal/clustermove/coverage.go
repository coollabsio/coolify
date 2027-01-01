package clustermove

import (
	"fmt"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// lostSetting is a setting of a v4 resource that the cluster resource does not have.
// A value equal to unset means that the setting is not set.
type lostSetting struct {
	label string
	unset any
}

var lostSettingsByTable = map[string]map[string]lostSetting{
	"applications": {
		"static_image":                        {"Static image", "nginx:alpine"},
		"install_command":                     {"Install command", nil},
		"build_command":                       {"Build command", nil},
		"custom_docker_build_options":         {"Custom Docker build options", nil},
		"ports_mappings":                      {"Port mappings (use Published Ports)", nil},
		"limits_memory_swap":                  {"Memory swap limit", "0"},
		"limits_memory_swappiness":            {"Memory swappiness", 60},
		"limits_cpuset":                       {"CPU set", nil},
		"limits_cpu_shares":                   {"CPU shares", 1024},
		"custom_nginx_configuration":          {"Custom Nginx configuration", nil},
		"custom_network_aliases":              {"Network aliases", nil},
		"max_restart_count":                   {"Restart limit", 0},
		"swarm_replicas":                      {"Swarm replicas", 1},
		"swarm_placement_constraints":         {"Swarm placement constraints", nil},
		"replicas":                            {"Replicas", 1},
		"load_balancer_strategy":              {"Load balancer strategy other than round robin (the cluster ingress balances round robin, with optional sticky sessions)", "round_robin"},
		"git_ssh_known_hosts":                 {"SSH known hosts", nil},
		"docker_compose_custom_start_command": {"Custom Docker Compose start command", nil},
		"docker_compose_custom_build_command": {"Custom Docker Compose build command", nil},
	},
	"application_settings": {
		"is_spa":                               {"Single page application mode", false},
		"is_log_drain_enabled":                 {"Log drain", false},
		"disable_build_cache":                  {"Disable build cache", false},
		"is_build_server_enabled":              {"Build server", false},
		"connect_to_docker_network":            {"Connect to the predefined network", false},
		"custom_internal_name":                 {"Custom internal name", nil},
		"is_consistent_container_name_enabled": {"Consistent container name", false},
		"custom_container_name_prefix":         {"Container name prefix", nil},
		"stop_grace_period":                    {"Stop grace period", nil},
		"is_image_scan_enabled":                {"Image scans", false},
		"is_pr_deployments_public_enabled":     {"Public pull request deployments", false},
		"is_raw_compose_deployment_enabled":    {"Raw Docker Compose deployment", false},
	},
	"services": {
		"connect_to_docker_network": {"Connect to the predefined network", false},
		"is_maintenance_enabled":    {"Maintenance mode", false},
	},
	"service_applications": {
		"is_log_drain_enabled":          {"Log drain", false},
		"is_gzip_enabled":               {"Gzip compression turned off", true},
		"is_stripprefix_enabled":        {"Strip prefix turned off", true},
		"redirect":                      {"Redirect between www and non-www", "both"},
		"is_force_https_enabled":        {"Force HTTPS turned off", true},
		"is_permanent_redirect_enabled": {"Permanent redirect", false},
		"max_restart_count":             {"Restart limit", 0},
		"traefik_certificate_resolver":  {"Traefik certificate resolver", nil},
	},
	"service_databases": {
		"is_public":              {"Public port (use Published Ports)", false},
		"is_log_drain_enabled":   {"Log drain", false},
		"is_gzip_enabled":        {"Gzip compression turned off", true},
		"is_stripprefix_enabled": {"Strip prefix turned off", true},
	},
	"databases": {
		"is_public":                 {"Public port (use Published Ports)", false},
		"ports_mappings":            {"Port mappings (use Published Ports)", nil},
		"limits_memory_swap":        {"Memory swap limit", "0"},
		"limits_memory_swappiness":  {"Memory swappiness", 60},
		"limits_cpuset":             {"CPU set", nil},
		"limits_cpu_shares":         {"CPU shares", 1024},
		"is_log_drain_enabled":      {"Log drain", false},
		"custom_docker_run_options": {"Custom Docker options (a cluster database has none, decision 0032)", nil},
		"health_check_enabled":      {"Health check turned off (the cluster database uses the health check of its engine)", true},
	},
}

// lostGroup maps a v4 table to the key of lostSettingsByTable.
func lostGroup(table string) string {
	if strings.HasPrefix(table, "standalone_") {
		return "databases"
	}
	return table
}

// lostSettingsOf lists the lost settings that have a value on the row.
func lostSettingsOf(table string, rec *apiwrite.Record) []string {
	group := lostGroup(table)
	settings := lostSettingsByTable[group]
	if len(settings) == 0 || rec == nil {
		return nil
	}
	var out []string
	for _, column := range lostColumns[group] {
		setting := settings[column]
		if !rec.Has(column) {
			continue
		}
		value := rec.Get(column)
		if isUnset(value, setting.unset) {
			continue
		}
		out = append(out, setting.label)
	}
	return out
}

// lostColumns keeps the column order of PHP LOST per table, so labels keep their order.
var lostColumns = func() map[string][]string {
	out := map[string][]string{
		"applications":         {"static_image", "install_command", "build_command", "custom_docker_build_options", "ports_mappings", "limits_memory_swap", "limits_memory_swappiness", "limits_cpuset", "limits_cpu_shares", "custom_nginx_configuration", "custom_network_aliases", "max_restart_count", "swarm_replicas", "swarm_placement_constraints", "replicas", "load_balancer_strategy", "git_ssh_known_hosts", "docker_compose_custom_start_command", "docker_compose_custom_build_command"},
		"application_settings": {"is_spa", "is_log_drain_enabled", "disable_build_cache", "is_build_server_enabled", "connect_to_docker_network", "custom_internal_name", "is_consistent_container_name_enabled", "custom_container_name_prefix", "stop_grace_period", "is_image_scan_enabled", "is_pr_deployments_public_enabled", "is_raw_compose_deployment_enabled"},
		"services":             {"connect_to_docker_network", "is_maintenance_enabled"},
		"service_applications": {"is_log_drain_enabled", "is_gzip_enabled", "is_stripprefix_enabled", "redirect", "is_force_https_enabled", "is_permanent_redirect_enabled", "max_restart_count", "traefik_certificate_resolver"},
		"service_databases":    {"is_public", "is_log_drain_enabled", "is_gzip_enabled", "is_stripprefix_enabled"},
		"databases":            {"is_public", "ports_mappings", "limits_memory_swap", "limits_memory_swappiness", "limits_cpuset", "limits_cpu_shares", "is_log_drain_enabled", "custom_docker_run_options", "health_check_enabled"},
	}
	return out
}()

func isUnset(value, unset any) bool {
	if value == nil || value == "" {
		return true
	}
	if unset == nil {
		return false
	}
	switch want := unset.(type) {
	case bool:
		switch v := value.(type) {
		case bool:
			return v == want
		case int64:
			return (v != 0) == want
		case float64:
			return (v != 0) == want
		}
		text := strings.ToLower(strings.TrimSpace(apiwrite.String(value)))
		return (text == "1" || text == "true" || text == "t" || text == "on" || text == "yes") == want
	case int:
		return numberEqual(value, float64(want))
	case int64:
		return numberEqual(value, float64(want))
	case float64:
		return numberEqual(value, want)
	case string:
		if text, ok := value.(string); ok {
			return text == want
		}
		if f, err := strconv.ParseFloat(apiwrite.String(value), 64); err == nil {
			if w, err := strconv.ParseFloat(want, 64); err == nil {
				return f == w
			}
		}
		return apiwrite.String(value) == want
	}
	return fmt.Sprint(value) == fmt.Sprint(unset)
}

func numberEqual(value any, want float64) bool {
	switch v := value.(type) {
	case int64:
		return float64(v) == want
	case int:
		return float64(v) == want
	case float64:
		return v == want
	}
	text := phpvalue.Trim(apiwrite.String(value))
	if f, err := strconv.ParseFloat(text, 64); err == nil {
		return f == want
	}
	return false
}

// lostSettings returns the settings that the cluster resource does not have.
func lostSettings(u *apiwrite.Unit, source *apiwrite.Record) ([]string, error) {
	kind := source.Model.Type
	if kind == "service" || (kind == "application" && source.Text("build_pack") == "dockercompose") {
		return stackLostSettings(u, source)
	}
	lost := lostSettingsOf(tableForKind(kind), source)
	if kind == "application" {
		settings, err := firstRecord(u, "application_setting", "application_id=$1", source.ID())
		if err != nil {
			return nil, err
		}
		if settings != nil {
			lost = append(lost, lostSettingsOf("application_settings", settings)...)
		}
		git := source.Text("build_pack") != "dockerimage"
		memory := apiwrite.String(source.Get("limits_memory"))
		cpus := apiwrite.String(source.Get("limits_cpus"))
		if git && ((memory != "" && memory != "0") || (cpus != "" && cpus != "0")) {
			lost = append(lost, "Resource limits (set them after the first deploy)")
		}
		if git && strings.TrimSpace(apiwrite.String(source.Get("start_command"))) != "" {
			lost = append(lost, "Start command (set it after the first deploy)")
		}
		if page := apiwrite.String(source.Get("maintenance_page")); page != "" && len(page) > 262144 {
			lost = append(lost, "Custom maintenance page larger than 256 KB (the cluster uses the default page)")
		}
		if settings != nil && !apiwrite.Bool(settings.Get("is_container_label_readonly_enabled")) && strings.TrimSpace(apiwrite.String(source.Get("custom_labels"))) != "" {
			lost = append(lost, "Edited container labels")
		}
		if git && strings.TrimSpace(apiwrite.String(source.Get("git_https_username"))) != "" {
			lost = append(lost, "HTTPS credentials of the repository")
		}
		server, err := destinationServer(u, source)
		if err != nil {
			return nil, err
		}
		generated := false
		for _, url := range strings.Split(apiwrite.String(source.Get("fqdn")), ",") {
			if isGeneratedDomain(server, strings.TrimSpace(url)) {
				generated = true
				break
			}
		}
		if generated {
			lost = append(lost, "Generated sslip.io domain of the v4 server")
		}
	} else {
		backups, err := u.List("scheduled_database_backup", "id", "database_type=$1 AND database_id=$2", source.Model.Class, source.ID())
		if err != nil {
			return nil, err
		}
		for _, backup := range backups {
			if !apiwrite.Bool(backup.Get("save_s3")) || backup.Raw("s3_storage_id") == nil {
				lost = append(lost, "Backup schedules without S3 storage (cluster databases back up only to S3; enable S3 on the schedule to move it)")
				break
			}
		}
		for _, backup := range backups {
			var count int
			if err := u.Tx.QueryRowContext(u.Ctx,
				"SELECT count(*) FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1 AND s3_storage_id IS DISTINCT FROM $2",
				backup.ID(), backup.Raw("s3_storage_id")).Scan(&count); err == nil && count > 0 {
				lost = append(lost, "Additional S3 storages of backup schedules (a cluster backup schedule uses one S3 storage)")
				break
			}
		}
	}
	hostFiles, err := u.Exists("local_file_volumes WHERE resource_type=$1 AND resource_id=$2 AND NOT is_directory AND is_host_file", source.Model.Class, source.ID())
	if err != nil {
		return nil, err
	}
	if hostFiles {
		lost = append(lost, "Mounts of host files")
	}
	// Settings that this Go version does not deploy on cluster applications yet.
	if kind == "application" {
		if apiwrite.Bool(source.Get("is_gpu_enabled")) {
			lost = append(lost, "GPU settings")
		}
		if strings.TrimSpace(apiwrite.String(source.Get("pre_deployment_command"))) != "" || strings.TrimSpace(apiwrite.String(source.Get("post_deployment_command"))) != "" {
			lost = append(lost, "Pre- and post-deployment commands")
		}
	}
	return unique(lost), nil
}

// tableForKind gives the v4 table name of a model kind.
func tableForKind(kind string) string {
	if strings.HasPrefix(kind, "standalone_") && kind != "standalone_sqlite" {
		return kind + "s"
	}
	return apiwrite.ModelOf(kind).Table
}

func unique(list []string) []string {
	out := make([]string, 0, len(list))
	for _, item := range list {
		found := false
		for _, have := range out {
			if have == item {
				found = true
				break
			}
		}
		if !found {
			out = append(out, item)
		}
	}
	return out
}
