package export

import (
	"database/sql"
	"errors"
	"slices"

	"app/internal/phpvalue"
	"app/internal/sqltext"
)

func (x Exporter) read(r resource) (*phpvalue.Map, error) {
	result := phpvalue.New("type", string(r.kind.name), "name", text(r.row, "name"))
	rows := map[string]*phpvalue.Map{r.kind.Table: r.row}
	if r.kind.name == "application" {
		settings, err := x.rows(`SELECT row_to_json(s) FROM application_settings s WHERE application_id=$1 ORDER BY id LIMIT 1`, r.id)
		if err != nil {
			return nil, err
		}
		if len(settings) == 1 {
			rows["application_settings"] = settings[0]
		}
	}
	readFields(result, r.kind.Fields, rows)
	if r.server.Valid {
		result.Set("server", r.server.String)
		if r.network.Valid {
			result.Set("destination", r.network.String)
		}
	}
	var err error
	switch r.kind.name {
	case "application":
		err = x.application(r, result, rows["application_settings"])
	case "service":
		err = x.service(r, result)
	}
	if err != nil {
		return nil, err
	}
	if err := x.children(r, result); err != nil {
		return nil, err
	}
	order(result, string(r.kind.name))
	return result, nil
}

var sortedGroups = map[string][]string{
	"application": {"source", "build", "image", "ports", "network", "health_check", "limits", "deployment", "preview", "swarm", "basic_auth", "restart", "maintenance", "settings", "compose"},
	"database":    {"credentials", "config", "public", "ports", "limits", "health_check", "settings", "ssl"},
}

func order(value *phpvalue.Map, kind string) {
	switch kind {
	case "service":
		value.Sort()
	case "application":
		orderApplication(value)
	default:
		value.Sort()
		for _, group := range sortedGroups["database"] {
			if child := value.Child(group); child != nil {
				child.Sort()
			}
		}
	}
}

func orderApplication(value *phpvalue.Map) {
	if build := value.Child("build"); build.Get("pack") == "dockerfile" && build.Get("dockerfile_location") == "/Dockerfile" {
		build.Delete("dockerfile_location")
	}
	value.Sort()
	for _, group := range sortedGroups["application"] {
		if child := value.Child(group); child != nil {
			orderApplication(child)
		}
	}
}

func (x Exporter) application(r resource, result, settings *phpvalue.Map) error {
	if truthy(r.row.Get("custom_healthcheck_found")) && !truthy(result.Child("health_check").Get("enabled")) {
		// The Dockerfile defines these values.
		if check := result.Child("health_check"); check != nil {
			check.Delete("interval", "timeout", "retries", "start_period")
			if check.Len() == 0 {
				result.Delete("health_check")
			}
		}
	}
	path, name, err := x.source(r.row)
	if err != nil {
		return err
	}
	if path != "" {
		result.SetPath("source."+path, name)
	}
	if domains := domainList(text(r.row, "fqdn")); len(domains) > 0 {
		result.Set("domains", domains)
	}
	readonly := settings.Get("is_container_label_readonly_enabled")
	if labels := text(r.row, "custom_labels"); readonly != nil && !truthy(readonly) && phpvalue.Filled(labels) {
		result.Set("labels", decodeBase64(labels))
	}
	return nil
}

var sourceTables = map[string][2]string{
	`App\Models\GithubApp`: {"github_app", "github_apps"},
	`App\Models\GitlabApp`: {"gitlab_app", "gitlab_apps"},
	`App\Models\GiteaApp`:  {"gitea_app", "gitea_apps"},
}

func (x Exporter) source(row *phpvalue.Map) (path, name string, err error) {
	table, id := "", row.Get("source_id")
	if row.Get("private_key_id") != nil && row.Get("source_type") == nil {
		path, table, id = "deploy_key", "private_keys", row.Get("private_key_id")
	} else if source, ok := sourceTables[text(row, "source_type")]; ok && id != nil {
		path, table = source[0], source[1]
		if path == "github_app" && toInt(id) == 0 {
			return "", "", nil
		}
	} else {
		return "", "", nil
	}
	err = x.Tx.QueryRowContext(x.Ctx, `SELECT name FROM `+sqltext.Name(table)+` WHERE id=$1`, toInt(id)).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return path, name, err
}

// These templates always connect to the predefined network.
var predefinedNetwork = []string{"pgadmin", "databasus", "redis-insight"}

func (x Exporter) service(r resource, result *phpvalue.Map) error {
	if template := text(r.row, "service_type"); phpvalue.Filled(template) {
		result.Set("template", template)
		if slices.Contains(predefinedNetwork, template) && truthy(r.row.Get("connect_to_docker_network")) {
			result.Delete("connect_to_docker_network")
		}
	} else {
		result.Set("compose", text(r.row, "docker_compose_raw"))
	}
	meta, _ := r.row.Get("config_meta").(*phpvalue.Map)
	managed, _ := meta.Get("managed_domains").([]any)
	services := phpvalue.New()
	for _, part := range []struct {
		table  sqltext.SQL
		fields []field
	}{{"service_applications", r.kind.Applications}, {"service_databases", r.kind.Databases}} {
		rows, err := x.rows(`SELECT row_to_json(c) FROM `+part.table+` c WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id`, r.id)
		if err != nil {
			return err
		}
		for _, row := range rows {
			entry := phpvalue.New()
			readFields(entry, part.fields, map[string]*phpvalue.Map{string(part.table): row})
			if domains := domainList(text(row, "fqdn")); len(domains) > 0 && slices.Contains(managed, row.Get("name")) {
				entry.Set("domains", domains)
			}
			if entry.Len() > 0 {
				services.Set(text(row, "name"), entry.Sort())
			}
		}
	}
	if services.Len() > 0 {
		result.Set("services", services.Sort())
	}
	return nil
}
