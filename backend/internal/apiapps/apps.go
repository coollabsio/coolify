// Package apiapps handles opt-in application reads against Coolify's PostgreSQL schema.
package apiapps

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/redaction"
)

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, kind string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	respond := func(code int, v any) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
	uuid := r.PathValue("uuid")
	if kind == "detail" && uuid == "0" {
		respond(400, map[string]string{"message": "UUID is required."})
		return
	}
	q := reader{db: db, p: p, servers: make(map[int64]map[string]any)}
	filter := url.Values{}
	if kind == "list" {
		filter = r.URL.Query()
		errs := validate(filter)
		limit, offset, failure := apipage.Pagination(r.URL.RawQuery)
		if failure != nil {
			for key, messages := range failure.Errors {
				errs[key] = messages
			}
		}
		q.limit, q.offset = limit, offset
		if len(errs) > 0 {
			respond(422, map[string]any{"message": "Validation failed.", "errors": errs})
			return
		}
	}
	result, err := q.read(r.Context(), kind, uuid, filter, w.Header())
	if errors.Is(err, sql.ErrNoRows) {
		respond(404, map[string]string{"message": "Application not found."})
		return
	}
	if err != nil {
		respond(500, map[string]string{"message": "Server Error"})
		return
	}
	respond(200, result)
}

func validate(values url.Values) map[string][]string {
	errs := map[string][]string{}
	for _, key := range []string{"name", "status", "project_uuid", "environment_uuid", "server_uuid", "tag"} {
		name := strings.ReplaceAll(key, "_", " ")
		add := func(rule string) { errs[key] = append(errs[key], "The "+name+" field "+rule+".") }
		for k := range values {
			if strings.HasPrefix(k, key+"[") {
				add("must be a string")
				break
			}
		}
		if !values.Has(key) {
			continue
		}
		value := strings.TrimSpace(values[key][len(values[key])-1])
		values.Set(key, value)
		if utf8.RuneCountInString(value) > 255 {
			add("must not be greater than 255 characters")
		}
	}
	return errs
}

// List mirrors the resource projection used inside environment details.
func List(ctx context.Context, db *sql.DB, p access.Principal, environmentUUID string) ([]map[string]any, error) {
	if environmentUUID == "" {
		return nil, sql.ErrNoRows
	}
	q := reader{db: db, p: p, servers: make(map[int64]map[string]any)}
	result, err := q.read(ctx, "environment", "", url.Values{"environment_uuid": {environmentUUID}}, nil)
	if err != nil {
		return nil, err
	}
	return result.([]map[string]any), nil
}

type reader struct {
	limit, offset int64
	db            *sql.DB
	p             access.Principal
	servers       map[int64]map[string]any
}
type record struct {
	id, projectID int64
	sensitive     bool
	raw           string
}

func (q *reader) records(ctx context.Context, kind, uuid string, f url.Values) ([]record, error) {
	cols := publicColumns
	if q.p.HasAbility("read:sensitive") {
		cols += ", docker_compose, " + sensitiveColumns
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
	rows, err := q.db.QueryContext(ctx, query, q.p.TeamID, uuid, f.Get("environment_uuid"), f.Get("project_uuid"), f.Get("name"), f.Get("tag"), f.Get("server_uuid"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []record
	for rows.Next() {
		var a record
		var project, environment, resource string
		if err := rows.Scan(&a.id, &a.projectID, &resource, &project, &environment, &a.raw); err != nil {
			return nil, err
		}
		if !q.p.CanReadResource(project, environment, resource) {
			continue
		}
		a.sensitive = q.p.CanReadResourceSecrets(project, environment, resource)
		if kind == "environment" {
			a.sensitive = q.p.Sensitive
		}
		records = append(records, a)
	}
	return records, rows.Err()
}

func (q *reader) read(ctx context.Context, kind, uuid string, f url.Values, headers http.Header) (any, error) {
	records, err := q.records(ctx, kind, uuid, f)
	if err != nil {
		return nil, err
	}
	if kind != "list" && kind != "environment" && len(records) == 0 {
		return nil, sql.ErrNoRows
	}
	if kind == "storages" {
		return Storages(ctx, q.db, `App\Models\Application`, records[0].id, records[0].sensitive)
	}
	if kind == "destinations" {
		return q.destinations(ctx, records[0].id)
	}
	allResources := kind == "environment" && f.Get("environment_uuid") == ""
	if allResources {
		slices.SortFunc(records, func(a, b record) int {
			return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.id, b.id))
		})
	}
	items := []map[string]any{}
	for _, a := range records {
		data, err := decode(a.raw)
		if err != nil {
			return nil, err
		}
		if err := prepare(data, a.sensitive, kind == "environment"); err != nil {
			return nil, err
		}
		if err := q.redactCompose(ctx, data, a.id); err != nil {
			return nil, err
		}
		if err := q.attachServers(ctx, data, a.id, kind == "environment"); err != nil {
			return nil, err
		}
		if kind == "detail" {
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
		items = append(items, data)
	}
	if q.limit > 0 {
		headers.Set("X-Total-Count", strconv.Itoa(len(items)))
		start := min(int64(len(items)), q.offset)
		items = items[start:min(int64(len(items)), start+q.limit)]
	}
	return items, nil
}

var gitCredentials = regexp.MustCompile(`(?i)^(https?://)[^/@\s\v]*@`)

func prepare(data map[string]any, sensitive, environment bool) error {
	if !environment {
		delete(data, "id")
	}
	if sensitive {
		if err := decryptFields(data, "manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea", "http_basic_auth_password"); err != nil {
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
		for key := range strings.SplitSeq(sensitiveColumns, ",") {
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
				data[key] = gitCredentials.ReplaceAllString(value, "$1")
			}
		}
	}
	for _, key := range []string{"noindex_domains", "docker_compose_image_overrides", "domain_dns_statuses", "domain_port_overrides"} {
		decodeArray(data, key)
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

func (q *reader) redactCompose(ctx context.Context, data map[string]any, id int64) error {
	generated, _ := data["docker_compose"].(string)
	if generated == "" {
		return nil
	}
	secrets, err := redaction.Load(ctx, q.db, "Application", id)
	if err != nil {
		return err
	}
	data["docker_compose"], err = secrets.Compose(q.p, &generated)
	return err
}

func decodeArray(data map[string]any, key string) {
	if text, ok := data[key].(string); ok {
		var decoded any
		_ = json.Unmarshal([]byte(text), &decoded)
		data[key] = decoded
	}
	if obj, ok := data[key].(map[string]any); ok && len(obj) == 0 {
		data[key] = []any{}
	}
}

func (q *reader) settings(ctx context.Context, id int64) (map[string]any, error) {
	var raw string
	err := q.db.QueryRowContext(ctx, `SELECT row_to_json(v) FROM (SELECT `+settingColumns+` FROM application_settings WHERE application_id=$1) v`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := decode(raw)
	if err != nil {
		return nil, err
	}
	decodeArray(data, "dismissed_recommendations")
	return data, nil
}
