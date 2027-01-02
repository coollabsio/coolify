package secrets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/secretmanager"
	"app/internal/sqltext"
)

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

type resource struct {
	id, environmentID           int64
	managed                     bool
	model, project, environment string
}

// Only the registered resource families can select a query. The database
// union follows STANDALONE_DATABASE_MODELS and excludes the instance database.
func lookup(ctx context.Context, db *sqltext.DB, kind, uuid string, team int64) (resource, error) {
	var q sqltext.SQL
	switch kind {
	case "applications":
		q = `SELECT id, environment_id, config_key, 'Application' AS model FROM applications WHERE deleted_at IS NULL AND uuid=$1`
	case "services":
		q = `SELECT id, environment_id, config_key, 'Service' AS model FROM services WHERE deleted_at IS NULL AND uuid=$1`
	case "databases":
		// InfluxDB has no config_key column and cannot be managed by coolify.json.
		q = `SELECT id, environment_id, config_key, 'StandalonePostgresql' AS model FROM standalone_postgresqls WHERE deleted_at IS NULL AND uuid=$1 AND id<>0
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneRedis' FROM standalone_redis WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneMongodb' FROM standalone_mongodbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneMysql' FROM standalone_mysqls WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneMariadb' FROM standalone_mariadbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneKeydb' FROM standalone_keydbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneDragonfly' FROM standalone_dragonflies WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneClickhouse' FROM standalone_clickhouses WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, NULL, 'StandaloneInfluxdb' FROM standalone_influxdbs WHERE deleted_at IS NULL AND uuid=$1
            UNION ALL SELECT id, environment_id, config_key, 'StandaloneSqlite' FROM standalone_sqlites WHERE deleted_at IS NULL AND uuid=$1`
	default:
		return resource{}, sql.ErrNoRows
	}
	var item resource
	err := db.QueryRowContext(ctx, `
        SELECT x.id,x.model,p.uuid,e.uuid,e.id,
        x.config_key IS NOT NULL AND EXISTS (SELECT 1 FROM environment_config_links c WHERE c.environment_id=e.id AND c.suspended_at IS NULL) FROM (`+q+`) x
        JOIN environments e ON e.id=x.environment_id
        JOIN projects p ON p.id=e.project_id WHERE p.team_id=$2`, uuid, team).Scan(&item.id, &item.model, &item.project, &item.environment, &item.environmentID, &item.managed)
	item.model = `App\Models\` + item.model
	return item, err
}

type source struct {
	Name      string          `json:"name"`
	Available bool            `json:"available"`
	Token     *string         `json:"integration_token_uuid"`
	Provider  *string         `json:"provider"`
	Settings  json.RawMessage `json:"settings"`
}

type option struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

func (item resource) sources(ctx context.Context, db *sqltext.DB, team int64, update bool) ([]source, error) {
	rows, err := db.QueryContext(ctx, `
        SELECT coalesce(l.name,'default'),integration_tokens.uuid,integration_tokens.provider, CASE WHEN l.settings::jsonb='{}' THEN '[]'::jsonb ELSE l.settings::jsonb END
        FROM secret_manager_links l LEFT JOIN integration_tokens ON integration_tokens.id=l.integration_token_id
        AND integration_tokens.team_id=$1 AND `+secretmanager.AllowedInEnvironment+`
        WHERE l.resourceable_type=$3 AND l.resourceable_id=$4 ORDER BY coalesce(l.name,'default') COLLATE "C"`, team, item.environmentID, item.model, item.id)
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
		s.Available = s.Token != nil
		if update && s.Available {
			s.Settings = settings
		} else {
			s.Token = nil
		}
		sources = append(sources, s)
	}
	return sources, rows.Err()
}

func (item resource) available(ctx context.Context, db *sqltext.DB, p access.Principal) ([]option, error) {
	rows, err := db.QueryContext(ctx, `
        SELECT uuid,name,provider FROM integration_tokens
        WHERE team_id=$1 AND `+secretmanager.LinkableTokens+`
        AND ($3 OR EXISTS (
            SELECT 1 FROM secret_manager_links l WHERE l.integration_token_id=integration_tokens.id AND l.resourceable_type=$4 AND l.resourceable_id=$5
        )) ORDER BY id`, p.TeamID, item.environmentID, p.CanUseTeamCredentials(), item.model, item.id)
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
		apipage.Message(w, 404, label+" not found.")
		return
	}
	if err != nil {
		apipage.Failed(w)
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
		apipage.Write(w, 422, map[string]any{"message": "Validation failed.", "errors": map[string][]string{"name": {"Use a source name of lowercase letters, digits, - and _ (up to 63 characters), starting with a letter or digit."}}})
		return
	}
	update := !item.managed && p.Allows("write", item.project, item.environment, uuid)
	sources, err := item.sources(r.Context(), c.DB, p.TeamID, update)
	if err != nil {
		apipage.Failed(w)
		return
	}
	choices := []option{}
	if update {
		choices, err = item.available(r.Context(), c.DB, p)
	}
	if err != nil {
		apipage.Failed(w)
		return
	}
	linked := false
	selected := source{Name: name}
	for _, s := range sources {
		if s.Name == name {
			linked = true
			selected = s
			break
		}
	}
	apipage.Write(w, 200, map[string]any{"name": name, "linked": linked, "available": selected.Available, "integration_token_uuid": selected.Token, "provider": selected.Provider, "settings": selected.Settings, "available_tokens": choices, "sources": sources})
}
