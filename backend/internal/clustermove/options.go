package clustermove

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/compose/php"
	"app/internal/dns"
	"app/internal/noderuntime"
	"app/internal/workload"
	"app/models"
)

var (
	stickyCookiePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	byteSizePattern     = regexp.MustCompile(`(?i)^\s*(\d+(?:\.\d+)?)\s*([kmgt]?)b?\s*$`)
)

const (
	minStickyAge = 60
	maxStickyAge = 365 * 24 * 60 * 60
	maxPageBytes = 262144
)

// runtimeValues are the v4 container options, labels, GPU, and deployment commands as columns of the cluster application.
func runtimeValues(source, settings *apiwrite.Record) *apiwrite.Map {
	values := apiwrite.M()
	for _, column := range []string{"custom_docker_run_options", "pre_deployment_command", "post_deployment_command"} {
		if apiwrite.Filled(source.Get(column)) {
			values.Set(column, source.Get(column))
		}
	}
	if labels := ownLabels(source, settings); labels != "" {
		values.Set("custom_labels", labels)
	}
	if isTrue(firstSetting(settings, "is_gpu_enabled")) {
		values.Set("is_gpu_enabled", true)
		for _, column := range []string{"gpu_count", "gpu_device_ids"} {
			if apiwrite.Filled(settings.Get(column)) {
				values.Set(column, settings.Get(column))
			}
		}
	}
	return values
}

// ownLabels are the container labels that the user edited in v4, without the labels of the proxies, Coolify, and Podman.
func ownLabels(source, settings *apiwrite.Record) string {
	text := strings.TrimSpace(source.Text("custom_labels"))
	if text == "" || settings == nil || isTrue(settings.Get("is_container_label_readonly_enabled")) {
		return ""
	}
	if decoded, ok := dns.DecodeLabels(text); ok {
		text = decoded
	}
	var lines []string
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		key, _, found := strings.Cut(strings.ToLower(line), "=")
		if found && !strings.HasPrefix(strings.TrimSpace(key), "traefik.") && !strings.HasPrefix(strings.TrimSpace(key), "caddy") && !noderuntime.ReservedLabel(key) {
			lines = append(lines, line)
		}
	}
	text = strings.Join(lines, "\n")
	if _, _, err := noderuntime.ParseLabels(text); err != nil {
		return ""
	}
	return text
}

func parseBytes(value any) (int64, bool) {
	text := strings.TrimSpace(php.String(value))
	match := byteSizePattern.FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	number, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, false
	}
	multiplier := float64(1)
	switch strings.ToLower(match[2]) {
	case "k":
		multiplier = 1024
	case "m":
		multiplier = 1024 * 1024
	case "g":
		multiplier = 1024 * 1024 * 1024
	case "t":
		multiplier = 1024 * 1024 * 1024 * 1024
	}
	bytes := int64(number * multiplier)
	return bytes, bytes >= 0
}

// stickySessionValues reads the v4 sticky session settings, with the cluster defaults for invalid values.
func stickySessionValues(source *apiwrite.Record) *apiwrite.Map {
	enabled := source.Model.Type == "application" && isTrue(source.Get("is_sticky_session_enabled"))
	cookie := strings.TrimSpace(source.Text("sticky_session_cookie_name"))
	var cookieValue any
	if stickyCookiePattern.MatchString(cookie) {
		cookieValue = cookie
	}
	var ageValue any
	if source.Raw("sticky_session_max_age") != nil {
		age := apiwrite.Int(source.Get("sticky_session_max_age"))
		if age >= minStickyAge && age <= maxStickyAge {
			ageValue = age
		}
	}
	return apiwrite.M("is_sticky_session_enabled", enabled, "sticky_session_cookie_name", cookieValue, "sticky_session_max_age", ageValue)
}

func maintenanceValues(source *apiwrite.Record) *apiwrite.Map {
	page := source.Text("maintenance_page")
	var pageValue any
	if page != "" && len(page) <= maxPageBytes && utf8.ValidString(page) {
		pageValue = page
	}
	return apiwrite.M("is_maintenance_enabled", apiwrite.Bool(source.Get("is_maintenance_enabled")), "maintenance_page", pageValue)
}

func isTrue(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case int:
		return v != 0
	}
	switch strings.ToLower(strings.TrimSpace(apiwrite.String(value))) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

// copyResourceGrants gives each member and API token with a grant on the v4 resource the same
// grant on the cluster resource (they point to resources by UUID).
func copyResourceGrants(u *apiwrite.Unit, fromUUID, toUUID string, team int64) error {
	copyGrants := func(value any) (string, bool, error) {
		var raw []byte
		switch v := value.(type) {
		case []byte:
			raw = v
		case string:
			raw = []byte(v)
		default:
			return "", false, nil
		}
		if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
			return "", false, nil
		}
		var list []map[string]any
		if err := json.Unmarshal(raw, &list); err != nil {
			return "", false, nil
		}
		added := []map[string]any{}
		for _, grant := range list {
			if scope, _ := grant["scope"].(string); scope == "resource" {
				if uuid, _ := grant["uuid"].(string); uuid == fromUUID {
					copied := map[string]any{}
					for k, v := range grant {
						copied[k] = v
					}
					copied["uuid"] = toUUID
					added = append(added, copied)
				}
			}
		}
		if len(added) == 0 {
			return "", false, nil
		}
		out := append(list, added...)
		encoded, err := json.Marshal(out)
		return string(encoded), err == nil, err
	}
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT id, access FROM team_user WHERE team_id=$1 AND access IS NOT NULL", team)
	if err != nil {
		return err
	}
	type update struct {
		table, idCol string
		id           int64
		value        string
	}
	var updates []update
	for rows.Next() {
		var id int64
		var access []byte
		if err := rows.Scan(&id, &access); err != nil {
			rows.Close()
			return err
		}
		value, changed, err := copyGrants(access)
		if err != nil {
			rows.Close()
			return err
		}
		if changed {
			updates = append(updates, update{"team_user", "id", id, value})
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	tokens, err := u.Tx.QueryContext(u.Ctx, "SELECT id, scopes FROM personal_access_tokens WHERE team_id=$1 AND scopes IS NOT NULL", strconv.FormatInt(team, 10))
	if err != nil {
		return err
	}
	for tokens.Next() {
		var id int64
		var scopes []byte
		if err := tokens.Scan(&id, &scopes); err != nil {
			tokens.Close()
			return err
		}
		value, changed, err := copyGrants(scopes)
		if err != nil {
			tokens.Close()
			return err
		}
		if changed {
			updates = append(updates, update{"personal_access_tokens", "id", id, value})
		}
	}
	if err := tokens.Close(); err != nil {
		return err
	}
	for _, item := range updates {
		column := map[string]string{"team_user": "access", "personal_access_tokens": "scopes"}[item.table]
		if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE "+item.table+" SET "+column+"=$1::json WHERE id=$2", item.value, item.id); err != nil {
			return err
		}
	}
	return nil
}

// applyApplicationOptions applies the options that need a second write after the workload exists.
func applyApplicationOptions(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record, workloadID int64, actor clusternode.Actor, requester *int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		w, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || w == nil {
			return err
		}
		settings, err := firstRecord(u, "application_setting", "application_id=$1", source.ID())
		if err != nil {
			return err
		}
		if values := runtimeValues(source, settings); values.Len() > 0 {
			if _, err := noderuntime.Update(u, w, values, requester); err != nil {
				return err
			}
		}
		options := apiwrite.M()
		if isTrue(source.Get("is_http_basic_auth_enabled")) && strings.TrimSpace(source.Text("http_basic_auth_username")) != "" && source.Text("http_basic_auth_password") != "" {
			options.Set("is_http_basic_auth_enabled", true)
			options.Set("http_basic_auth_username", source.Text("http_basic_auth_username"))
			options.Set("http_basic_auth_password", source.Text("http_basic_auth_password"))
		}
		if allow := strings.TrimSpace(source.Text("ip_allowlist")); allow != "" {
			options.Set("ingress_allowed_ips", workload.SplitRanges(allow))
		}
		if options.Len() > 0 {
			if err := workload.SaveIngress(u, workloadID, workload.SettingsChange{Options: &apiwrite.Input{Map: options}, Sees: seer(actor)}); err != nil {
				return err
			}
		}
		return nil
	})
}
