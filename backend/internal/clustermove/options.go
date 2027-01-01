package clustermove

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/compose/php"
	"app/internal/dockerconf"
	"app/internal/isolation"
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

// runtimeOptionsFromCustom parses v4 Custom Docker Options into the runtime_options of a cluster
// application. It rejects flags that Nodes cannot run, with the text for the user.
func runtimeOptionsFromCustom(custom string) (*apiwrite.Map, error) {
	custom = strings.TrimSpace(custom)
	if custom == "" {
		return nil, nil
	}
	if len(custom) > 16384 {
		return nil, fmt.Errorf("Custom Docker Options can have at most 16384 characters.")
	}
	otherPages := map[string]string{
		"-e": "Environment Variables", "--env": "Environment Variables", "--env-file": "Environment Variables",
		"-v": "Persistent Storage", "--volume": "Persistent Storage", "--mount": "Persistent Storage",
		"-p": "Published Ports", "--publish": "Published Ports", "-P": "Published Ports", "--expose": "Published Ports",
		"-m": "Resource Limits", "--memory": "Resource Limits", "--memory-reservation": "Resource Limits",
		"--cpus": "Resource Limits", "--cpu-shares": "Resource Limits",
		"-u": "the user of the image", "--user": "the user of the image", "--health-cmd": "Healthcheck",
		"--restart": "the restart policy of Coolify", "-l": "Container Labels", "--label": "Container Labels",
	}
	for _, flag := range dockerconf.UnsupportedRunOptions(custom) {
		if page := otherPages[flag]; page != "" {
			return nil, fmt.Errorf("Nodes do not support the Docker option %s. Use %s instead.", flag, page)
		}
		return nil, fmt.Errorf("Nodes do not support the Docker option %s.", flag)
	}
	compose := dockerconf.RunOptions(custom)
	refused := []struct{ key, flag, reason string }{
		{"privileged", "--privileged", "it gives the container root on the server"},
		{"devices", "--device", "it gives the container a device of the server. Use the GPU settings for a GPU"},
		{"ip", "--ip", "Coolify gives each container its address, and the cluster firewall uses it"},
		{"ip6", "--ip6", "Coolify gives each container its address, and the cluster firewall uses it"},
		{"dns", "--dns", "the container must use the DNS of the cluster for service discovery"},
		{"runtime", "--runtime", "a server has one container runtime. A GPU uses CDI, not the NVIDIA runtime"},
	}
	for _, ref := range refused {
		if php.Truthy(compose.Get(ref.key)) {
			return nil, fmt.Errorf("Nodes do not support the Docker option %s, because %s.", ref.flag, ref.reason)
		}
	}
	// Options that this version of the Go worker cannot hand to Sentinel yet.
	for _, key := range []string{"init", "hostname", "entrypoint", "extra_hosts"} {
		if php.Truthy(compose.Get(key)) {
			return nil, fmt.Errorf("Nodes do not support the Docker option --%s in this version of Coolify.", key)
		}
	}
	if devices := compose.Array("deploy"); devices != nil {
		if resources := devices.Array("resources"); resources != nil {
			if reservations := resources.Array("reservations"); reservations != nil && php.Truthy(reservations.Get("devices")) {
				return nil, fmt.Errorf("Nodes do not support the Docker option --gpus. Use the GPU settings instead.")
			}
		}
	}
	options := apiwrite.M()
	if value := compose.Get("shm_size"); !php.Blank(value) {
		size, ok := parseBytes(value)
		if !ok || size <= 0 {
			return nil, fmt.Errorf("--shm-size must be a size, for example 256m or 1g.")
		}
		options.Set("shm_size_bytes", size)
	}
	if value := compose.Get("tmpfs"); !php.Blank(value) {
		var list []any
		for _, entry := range listOf(value) {
			text := php.String(entry)
			path, optionsText, _ := strings.Cut(text, ":")
			if !strings.HasPrefix(path, "/") || path == "/" {
				return nil, fmt.Errorf("--tmpfs %s needs an absolute path inside the container.", text)
			}
			var size int64
			if optionsText != "" {
				for _, option := range strings.Split(optionsText, ",") {
					if option == "" {
						continue
					}
					sizeText, isSize := strings.CutPrefix(option, "size=")
					parsed, ok := parseBytes(sizeText)
					if !isSize || !ok {
						return nil, fmt.Errorf("--tmpfs %s: Nodes support only size=, for example /tmp:size=64m.", text)
					}
					size = parsed
				}
			}
			list = append(list, apiwrite.M("path", path, "size_bytes", size))
		}
		if len(list) > 0 {
			options.Set("tmpfs", list)
		}
	}
	if value := compose.Get("ulimits"); value != nil {
		if ulimits, ok := value.(*php.Array); ok {
			var list []any
			names := []string{"nofile", "nproc", "memlock", "core", "stack", "msgqueue", "sigpending", "rtprio"}
			for _, key := range ulimits.StringKeys() {
				if !containsString(names, key) {
					return nil, fmt.Errorf("Nodes do not support the ulimit %s.", key)
				}
				raw := ulimits.Get(key)
				soft, hard := int64(0), int64(0)
				if pair, ok := raw.(*php.Array); ok {
					soft, hard = int64(php.Int(pair.Get("soft"))), int64(php.Int(pair.Get("hard")))
				} else if n, err := strconv.ParseInt(strings.TrimSpace(php.String(raw)), 10, 64); err == nil {
					soft, hard = n, n
				} else {
					return nil, fmt.Errorf("Nodes do not support the ulimit %s.", key)
				}
				list = append(list, apiwrite.M("name", key, "soft", soft, "hard", hard))
			}
			if len(list) > 0 {
				options.Set("ulimits", list)
			}
		}
	}
	if php.Truthy(compose.Get("tty")) {
		options.Set("tty", true)
	}
	if php.Truthy(compose.Get("stdin_open")) {
		options.Set("stdin_open", true)
	}
	if php.Truthy(compose.Get("read_only")) {
		options.Set("read_only", true)
	}
	if value := compose.Get("pids_limit"); value != nil {
		limit := php.Int(value)
		if limit != -1 && (limit < 1 || limit > 4194304) {
			return nil, fmt.Errorf("--pids-limit must be -1 or 1 to 4194304.")
		}
		options.Set("pids_limit", int64(limit))
	}
	sysctls := []isolation.Sysctl{}
	for _, item := range listOf(compose.Get("sysctls")) {
		name, value, found := strings.Cut(php.String(item), "=")
		if found {
			sysctls = append(sysctls, isolation.Sysctl{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value)})
		}
	}
	values := isolation.Values{
		CapAdd: stringList(compose.Get("cap_add")), CapDrop: stringList(compose.Get("cap_drop")),
		SecurityOpt: stringList(compose.Get("security_opt")), Sysctls: sysctls,
	}
	if err := isolation.Parse(values, options); err != nil {
		return nil, fmt.Errorf("Custom Docker Options %s.", err.Error())
	}
	if options.Len() == 0 {
		return nil, nil
	}
	return options, nil
}

func listOf(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case []string:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = item
		}
		return out
	case *php.Array:
		return v.Values()
	case nil:
		return nil
	}
	return []any{value}
}

func stringList(value any) []string {
	var out []string
	for _, item := range listOf(value) {
		for _, part := range strings.Split(php.String(item), ",") {
			if part = strings.TrimSpace(part); part != "" && !containsString(out, part) {
				out = append(out, part)
			}
		}
	}
	return out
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
func applyApplicationOptions(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record, workloadID int64, actor clusternode.Actor) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		w, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
		if err != nil || w == nil {
			return err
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
