package secrets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"app/internal/access"
	"app/internal/api"
)

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func respond(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(result)
}

func failure(w http.ResponseWriter) {
	respond(w, 500, map[string]string{"message": "Server Error"})
}

func missing(w http.ResponseWriter, kind string) {
	respond(w, 404, map[string]string{"message": kind + " not found."})
}

type resource struct {
	id                          int64
	model, project, environment string
}

// Only the registered resource families can select a query. The database
// union follows STANDALONE_DATABASE_MODELS and excludes the instance database.
func lookup(ctx context.Context, db *sql.DB, kind, uuid string, team int64) (resource, error) {
	var q string
	switch kind {
	case "applications":
		q = `SELECT id, environment_id, 'Application' AS model FROM applications WHERE deleted_at IS NULL AND uuid=$1`
	case "services":
		q = `SELECT id, environment_id, 'Service' AS model FROM services WHERE deleted_at IS NULL AND uuid=$1`
	case "databases":
		q = `SELECT id, environment_id, 'StandalonePostgresql' AS model FROM standalone_postgresqls WHERE deleted_at IS NULL AND uuid=$1 AND id<>0
            UNION ALL SELECT id, environment_id, 'StandaloneRedis' FROM standalone_redis WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneMongodb' FROM standalone_mongodbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneMysql' FROM standalone_mysqls WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneMariadb' FROM standalone_mariadbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneKeydb' FROM standalone_keydbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneDragonfly' FROM standalone_dragonflies WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneClickhouse' FROM standalone_clickhouses WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneInfluxdb' FROM standalone_influxdbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, 'StandaloneSqlite' FROM standalone_sqlites WHERE deleted_at IS NULL AND uuid=$1`
	default:
		return resource{}, sql.ErrNoRows
	}
	var item resource
	err := db.QueryRowContext(ctx, `
        SELECT x.id,x.model,p.uuid,e.uuid FROM (`+q+`) x
        JOIN environments e ON e.id=x.environment_id
        JOIN projects p ON p.id=e.project_id WHERE p.team_id=$2`, uuid, team).Scan(&item.id, &item.model, &item.project, &item.environment)
	item.model = `App\Models\` + item.model
	return item, err
}

type source struct {
	Name     string          `json:"name"`
	Token    *string         `json:"integration_token_uuid"`
	Provider *string         `json:"provider"`
	Settings json.RawMessage `json:"settings"`
}

type option struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

func (item resource) sources(ctx context.Context, db *sql.DB, team int64) ([]source, error) {
	rows, err := db.QueryContext(ctx, `
        SELECT coalesce(l.name,'default'),t.uuid,t.provider, CASE WHEN l.settings::jsonb='{}' THEN '[]'::jsonb ELSE l.settings::jsonb END
        FROM secret_manager_links l JOIN integration_tokens t ON t.id=l.integration_token_id AND t.team_id=$1
        WHERE l.resourceable_type=$2 AND l.resourceable_id=$3 ORDER BY coalesce(l.name,'default') COLLATE "C"`, team, item.model, item.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sources := []source{}
	for rows.Next() {
		var s source
		var settings []byte
		if err := rows.Scan(&s.Name, &s.Token, &s.Provider, &settings); err != nil {
			return nil, err
		}
		s.Settings = settings
		sources = append(sources, s)
	}
	return sources, rows.Err()
}

func (item resource) available(ctx context.Context, db *sql.DB, p access.Principal) ([]option, error) {
	rows, err := db.QueryContext(ctx, `
        SELECT t.uuid,t.name,t.provider FROM integration_tokens t
        WHERE t.team_id=$1 AND t.provider IN ('doppler','infisical','vault') AND t.capabilities::jsonb ? 'secrets'
        AND ($2 OR EXISTS (
            SELECT 1 FROM secret_manager_links l WHERE l.integration_token_id=t.id AND l.resourceable_type=$3 AND l.resourceable_id=$4
        )) ORDER BY t.id`, p.TeamID, p.CanUseTeamCredentials(), item.model, item.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tokens := []option{}
	for rows.Next() {
		var t option
		if err := rows.Scan(&t.UUID, &t.Name, &t.Provider); err != nil {
			return nil, err
		}
		tokens = append(tokens, t)
	}
	return tokens, rows.Err()
}

func Application(c *api.Context) { show(c, "applications", "Application") }
func Service(c *api.Context)     { show(c, "services", "Service") }
func Database(c *api.Context)    { show(c, "databases", "Database") }

// show returns source coordinates only. No secret values are fetched.
func show(c *api.Context, kind, label string) {
	w, r, p := c.W, c.R, c.P
	uuid := r.PathValue("uuid")
	item, err := lookup(r.Context(), c.DB, kind, uuid, p.TeamID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanReadResource(item.project, item.environment, uuid)) {
		missing(w, label)
		return
	}
	if err != nil {
		failure(w)
		return
	}
	name := "default"
	for key, values := range r.URL.Query() {
		if key == "name" {
			name = strings.TrimSpace(values[len(values)-1])
		}
		if strings.HasPrefix(key, "name[") {
			name = ""
			break
		}
	}
	if !validName.MatchString(name) {
		respond(w, 422, map[string]any{"message": "Validation failed.", "errors": map[string][]string{"name": {"Use a source name of lowercase letters, digits, - and _ (up to 63 characters), starting with a letter or digit."}}})
		return
	}
	sources, err := item.sources(r.Context(), c.DB, p.TeamID)
	if err != nil {
		failure(w)
		return
	}
	choices, err := item.available(r.Context(), c.DB, p)
	if err != nil {
		failure(w)
		return
	}
	selected := source{Name: name}
	for _, s := range sources {
		if s.Name == name {
			selected = s
			break
		}
	}
	respond(w, 200, map[string]any{"name": name, "linked": selected.Token != nil, "integration_token_uuid": selected.Token, "provider": selected.Provider, "settings": selected.Settings, "available_tokens": choices, "sources": sources})
}
