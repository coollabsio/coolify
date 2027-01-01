package apiview

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/redaction"
	"app/internal/resourcestatus"
)

type ApplicationReader struct {
	Limit, Offset int64
	DB            *sql.DB
	Principal     access.Principal
	Servers       map[int64]map[string]any
}

type applicationRecord struct {
	id, projectID int64
	sensitive     bool
	raw           string
}

func (q *ApplicationReader) records(ctx context.Context, kind, uuid string, f url.Values) ([]applicationRecord, error) {
	cols := applicationPublicColumns
	if q.Principal.HasAbility("read:sensitive") {
		cols += ", docker_compose, " + applicationSensitiveColumns
		if kind == "environment" {
			cols += ", domain_port_overrides, domain_dns_statuses"
		}
	}
	if kind == "storages" || kind == "destinations" {
		cols = "id,uuid,environment_id,name,destination_type,destination_id"
	}
	query := `SELECT a.id,p.id,a.uuid,p.uuid,e.uuid,row_to_json(a)
 FROM (SELECT ` + cols + ` FROM applications WHERE deleted_at IS NULL) a
 JOIN environments e ON e.id=a.environment_id
 JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND ($2='' OR a.uuid=$2)
 AND ($3='' OR e.uuid=$3) AND ($4='' OR p.uuid=$4)
 AND ($5='' OR strpos(lower(a.name),lower($5))>0)
 AND ($6='' OR EXISTS (SELECT 1 FROM taggables g JOIN tags t ON t.id=g.tag_id
 WHERE g.taggable_id=a.id AND g.taggable_type='App\Models\Application' AND t.team_id=$1 AND t.name=$6))
 AND ($7='' OR EXISTS(SELECT 1 FROM servers s WHERE s.team_id=$1 AND s.uuid=$7 AND s.deleted_at IS NULL AND (
   (a.destination_type='App\Models\StandaloneDocker' AND EXISTS (SELECT 1 FROM standalone_dockers d WHERE d.id=a.destination_id AND d.server_id=s.id))
 OR (a.destination_type='App\Models\SwarmDocker' AND EXISTS (SELECT 1 FROM swarm_dockers d WHERE d.id=a.destination_id AND d.server_id=s.id))
 OR EXISTS (SELECT 1 FROM additional_destinations x WHERE x.application_id=a.id AND x.server_id=s.id))))
 ORDER BY a.name,a.id`
	rows, err := q.DB.QueryContext(ctx, query, q.Principal.TeamID, uuid, f.Get("environment_uuid"), f.Get("project_uuid"), f.Get("name"), f.Get("tag"), f.Get("server_uuid"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []applicationRecord
	for rows.Next() {
		var a applicationRecord
		var project, environment, resource string
		if err := rows.Scan(&a.id, &a.projectID, &resource, &project, &environment, &a.raw); err != nil {
			return nil, err
		}
		if !q.Principal.CanReadResource(project, environment, resource) {
			continue
		}
		a.sensitive = q.Principal.CanReadResourceSecrets(project, environment, resource)
		if kind == "environment" {
			a.sensitive = q.Principal.Sensitive
		}
		records = append(records, a)
	}
	return records, rows.Err()
}

func (q *ApplicationReader) Fetch(ctx context.Context, kind, uuid string, f url.Values, headers http.Header) (any, error) {
	records, err := q.records(ctx, kind, uuid, f)
	if err != nil {
		return nil, err
	}
	if kind != "list" && kind != "environment" && len(records) == 0 {
		return nil, sql.ErrNoRows
	}
	if kind == "storages" {
		return ApplicationStorages(ctx, q.DB, `App\Models\Application`, records[0].id, records[0].sensitive)
	}
	if kind == "destinations" {
		return q.destinations(ctx, records[0].id)
	}
	ids := make([]int64, 0, len(records))
	for _, a := range records {
		ids = append(ids, a.id)
	}
	locations, err := q.locations(ctx, ids...)
	if err != nil {
		return nil, err
	}
	allResources := kind == "environment" && f.Get("environment_uuid") == ""
	if allResources {
		slices.SortFunc(records, func(a, b applicationRecord) int {
			return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.id, b.id))
		})
	}
	items, shown := []map[string]any{}, []int64{}
	for _, a := range records {
		data, err := decodeApplicationRow(a.raw)
		if err != nil {
			return nil, err
		}
		if err := prepareApplication(data, a.sensitive, kind == "environment"); err != nil {
			return nil, err
		}
		if err := q.attachServers(ctx, data, a.id, locations[a.id], kind == "environment"); err != nil {
			return nil, err
		}
		if kind == "detail" {
			if err := q.redactCompose(ctx, data, a.id); err != nil {
				return nil, err
			}
			settings, err := q.settings(ctx, a.id)
			if err != nil {
				return nil, err
			}
			data["settings"] = settings
			return data, nil
		}
		if !strings.Contains(strings.ToLower(data["status"].(string)), strings.ToLower(f.Get("status"))) {
			continue
		}
		if allResources {
			data["laravel_through_key"] = a.projectID
		}
		items, shown = append(items, data), append(shown, a.id)
	}
	if q.Limit > 0 {
		headers.Set("X-Total-Count", strconv.Itoa(len(items)))
		start := min(int64(len(items)), q.Offset)
		end := min(int64(len(items)), start+q.Limit)
		items, shown = items[start:end], shown[start:end]
	}
	// Only the shown applications need their secrets.
	for i, data := range items {
		if err := q.redactCompose(ctx, data, shown[i]); err != nil {
			return nil, err
		}
	}
	return items, nil
}

var applicationGitCredentials = regexp.MustCompile(`(?i)^(https?://)[^/@\s\v]*@`)

func prepareApplication(data map[string]any, sensitive, environment bool) error {
	if !environment {
		delete(data, "id")
	}
	if sensitive {
		if err := decryptApplicationFields(data, "manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea", "http_basic_auth_password"); err != nil {
			return err
		}
		if text, ok := data["custom_nginx_configuration"].(string); ok {
			decoded, err := base64.StdEncoding.DecodeString(text)
			if err != nil {
				return err
			}
			data["custom_nginx_configuration"] = string(decoded)
		}
	} else {
		for key := range strings.SplitSeq(applicationSensitiveColumns, ",") {
			delete(data, strings.TrimSpace(key))
		}
		for _, key := range []string{"docker_compose", "domain_dns_statuses", "domain_port_overrides"} {
			delete(data, key)
		}
		if !environment {
			delete(data, "private_key_id")
		}
		for _, key := range []string{"git_repository", "git_full_url"} {
			if value, ok := data[key].(string); ok {
				data[key] = applicationGitCredentials.ReplaceAllString(value, "$1")
			}
		}
	}
	for _, key := range []string{"noindex_domains", "docker_compose_image_overrides", "domain_dns_statuses", "domain_port_overrides"} {
		decodeApplicationArray(data, key)
	}
	if text, ok := data["custom_network_aliases"].(string); ok {
		var aliases []string
		if json.Unmarshal([]byte(text), &aliases) == nil {
			data["custom_network_aliases"] = strings.Join(aliases, ",")
		}
	}
	if text, ok := data["last_online_at"].(string); ok {
		data["last_online_at"] = strings.Replace(text, "T", " ", 1)
	}
	return nil
}

func (q *ApplicationReader) redactCompose(ctx context.Context, data map[string]any, id int64) error {
	generated, _ := data["docker_compose"].(string)
	if generated == "" {
		return nil
	}
	secrets, err := redaction.Load(ctx, q.DB, "Application", id)
	if err != nil {
		return err
	}
	data["docker_compose"], err = secrets.Compose(q.Principal, &generated)
	return err
}

func decodeApplicationArray(data map[string]any, key string) {
	if text, ok := data[key].(string); ok {
		var decoded any
		_ = json.Unmarshal([]byte(text), &decoded)
		data[key] = decoded
	}
	if obj, ok := data[key].(map[string]any); ok && len(obj) == 0 {
		data[key] = []any{}
	}
}

func (q *ApplicationReader) settings(ctx context.Context, id int64) (map[string]any, error) {
	var raw string
	err := q.DB.QueryRowContext(ctx, `SELECT row_to_json(v) FROM (SELECT `+applicationSettingColumns+` FROM application_settings WHERE application_id=$1) v`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := decodeApplicationRow(raw)
	if err != nil {
		return nil, err
	}
	decodeApplicationArray(data, "dismissed_recommendations")
	return data, nil
}

func (q *ApplicationReader) locations(ctx context.Context, ids ...int64) (map[int64][]applicationDestination, error) {
	rows, err := q.DB.QueryContext(ctx, applicationDestinationSQL, ids, q.Principal.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	locations := map[int64][]applicationDestination{}
	for rows.Next() {
		var app int64
		var raw string
		var d applicationDestination
		if err := rows.Scan(&app, &raw, &d.uuid, &d.serverID, &d.id, &d.status); err != nil {
			return nil, err
		}
		d.data, err = decodeApplicationRow(raw)
		if err != nil {
			return nil, err
		}
		delete(d.data, "kind")
		locations[app] = append(locations[app], d)
	}
	return locations, rows.Err()
}

func (q *ApplicationReader) destinations(ctx context.Context, id int64) ([]map[string]any, error) {
	locations, err := q.locations(ctx, id)
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for _, d := range locations[id] {
		result = append(result, map[string]any{"uuid": d.data["uuid"], "name": d.data["name"], "network": d.data["network"], "server_uuid": d.uuid, "server_id": d.serverID, "is_primary": d.status == nil})
	}
	return result, nil
}

func (q *ApplicationReader) attachServers(ctx context.Context, data map[string]any, id int64, locations []applicationDestination, environment bool) error {
	var replicas []string
	additional := []map[string]any{}
	healthy := false
	data["destination"] = nil
	for _, d := range locations {
		server, ok := q.Servers[d.serverID]
		if !ok {
			var err error
			if environment || d.status != nil {
				server, err = NestedServerPublicSettings(ctx, q.DB, q.Principal, d.serverID)
			} else {
				server, err = NestedServer(ctx, q.DB, q.Principal, d.serverID)
			}
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			q.Servers[d.serverID] = server
		}
		if d.status == nil {
			healthy = serverFunctional(server)
			d.data["server"] = server
			data["destination"] = d.data
			continue
		}
		child := maps.Clone(server)
		if !healthy {
			delete(child, "settings")
		} else {
			healthy = serverFunctional(server)
		}
		child["pivot"] = map[string]any{"application_id": id, "server_id": d.serverID, "standalone_docker_id": d.id, "status": *d.status}
		additional = append(additional, child)
		replicas = append(replicas, *d.status)
	}
	data["server_status"] = healthy
	data["additional_servers"] = additional
	data["additional_servers_count"] = len(additional)
	data["additional_networks_count"] = len(additional)
	status, _ := data["status"].(string)
	data["status"] = resourcestatus.DestinationStatus(status, replicas)
	return nil
}
