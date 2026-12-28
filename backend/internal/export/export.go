// Package export builds the coolify.json file of an environment from the database.
package export

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/phpvalue"

	"go.laravel.com/crypt"
)

const schemaURL = "https://cdn.coollabs.io/coolify/schemas/coolify.v1.json"

type Scope struct {
	environment                           int64
	name, EnvironmentUUID, ProjectUUID    string
	mode, branch, linkServer, linkNetwork sql.NullString
}

func (s *Scope) Load(ctx context.Context, tx apiwrite.Querier, team int64, where string, value any) error {
	return tx.QueryRowContext(ctx, `
 SELECT e.id,e.name,e.uuid,p.uuid,l.mode,l.branch,s.name,
 CASE WHEN COALESCE(d.server_id,w.server_id)=s.id AND `+destinationCount("s.id")+`>1 THEN COALESCE(d.network,w.network) END
 FROM environments e JOIN projects p ON p.id=e.project_id
 LEFT JOIN environment_config_links l ON l.environment_id=e.id
 LEFT JOIN servers s ON s.id=l.read_server_id AND s.deleted_at IS NULL
 LEFT JOIN standalone_dockers d ON d.id=l.destination_id AND l.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=l.destination_id AND l.destination_type='App\Models\SwarmDocker'
 WHERE p.team_id=$1 AND `+where, team, value).Scan(&s.environment, &s.name, &s.EnvironmentUUID, &s.ProjectUUID, &s.mode, &s.branch, &s.linkServer, &s.linkNetwork)
}

func destinationCount(server string) string {
	return `((SELECT count(*) FROM standalone_dockers x WHERE x.server_id=` + server + `)+(SELECT count(*) FROM swarm_dockers x WHERE x.server_id=` + server + `))`
}

type Exporter struct {
	Ctx   context.Context
	Tx    apiwrite.Querier
	Crypt *crypt.Encrypter
	Root  string
}

type resource struct {
	kind   kind
	id     int64
	uuid   string
	row    *phpvalue.Map
	server sql.NullString
	// network is set when the server has more than one destination.
	network sql.NullString
}

func (x Exporter) Export(s Scope, p access.Principal, only string) (*phpvalue.Map, error) {
	var resources []resource
	taken := map[string]bool{}
	for _, k := range kinds {
		found, err := x.resources(k, s.environment)
		if err != nil {
			return nil, err
		}
		for _, r := range found {
			if !p.CanReadResource(s.ProjectUUID, s.EnvironmentUUID, r.uuid) {
				continue
			}
			// A proposed key never takes the key of a managed resource.
			if key := text(r.row, "config_key"); key != "" {
				taken[key] = true
			}
			if only == "" || r.uuid == only {
				resources = append(resources, r)
			}
		}
	}
	entries := phpvalue.New()
	imports := []any{}
	for _, r := range resources {
		key := text(r.row, "config_key")
		if r.row.Get("config_key") == nil {
			key = proposeKey(text(r.row, "name"), taken)
			taken[key] = true
			imports = append(imports, phpvalue.New("to", key, "uuid", r.uuid))
		}
		entry, err := x.read(r)
		if err != nil {
			return nil, err
		}
		if entry.Get("name") == key {
			entry.Delete("name")
		}
		if s.linkServer.Valid && entry.Get("server") == s.linkServer.String && entry.Get("destination") == nullable(s.linkNetwork) {
			entry.Delete("server", "destination")
		}
		entries.Set(key, entry)
	}
	branch := any("main")
	if s.mode.String == "git" {
		branch = nullable(s.branch)
	}
	environment := phpvalue.New("branch", branch)
	if len(imports) > 0 {
		environment.Set("import", imports)
	}
	file := phpvalue.New("$schema", schemaURL, "version", 1, "resources", entries, "environments", phpvalue.New(s.name, environment))
	if entries.Len() == 0 {
		file.Set("resources", struct{}{})
	}
	return file, nil
}

func nullable(s sql.NullString) any {
	if s.Valid {
		return s.String
	}
	return nil
}

var notInKey = regexp.MustCompile(`[^a-z0-9]+`)

func proposeKey(name string, taken map[string]bool) string {
	base := strings.Trim(notInKey.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if base == "" {
		base = "resource"
	} else if base[0] < 'a' {
		base = "resource-" + base
	}
	key := limitKey(base, "")
	for suffix := 2; taken[key]; suffix++ {
		key = limitKey(base, "-"+strconv.Itoa(suffix))
	}
	return key
}

func limitKey(base, suffix string) string {
	return strings.TrimRight(base[:min(len(base), 63-len(suffix))], "-") + suffix
}

func (x Exporter) resources(k kind, environment int64) ([]resource, error) {
	rows, err := x.Tx.QueryContext(x.Ctx, `
 SELECT r.id,r.uuid,row_to_json(r),s.name,CASE WHEN `+destinationCount("s.id")+`>1 THEN COALESCE(d.network,w.network) END
 FROM `+k.Table+` r
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
 LEFT JOIN servers s ON s.id=COALESCE(d.server_id,w.server_id) AND s.deleted_at IS NULL
 WHERE r.environment_id=$1 AND r.id<>0 AND r.deleted_at IS NULL ORDER BY r.id`, environment)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []resource
	for rows.Next() {
		r := resource{kind: k}
		var raw []byte
		if err := rows.Scan(&r.id, &r.uuid, &raw, &r.server, &r.network); err != nil {
			return nil, err
		}
		if r.row, err = decodeRow(raw); err != nil {
			return nil, err
		}
		found = append(found, r)
	}
	return found, rows.Err()
}

func decodeRow(raw []byte) (*phpvalue.Map, error) {
	value, err := phpvalue.Decode(raw)
	if err != nil {
		return nil, err
	}
	row, ok := value.(*phpvalue.Map)
	if !ok {
		return nil, errors.New("unexpected row")
	}
	return row, nil
}

// rows runs a query that gives one JSON object per row.
func (x Exporter) rows(query string, args ...any) ([]*phpvalue.Map, error) {
	rows, err := x.Tx.QueryContext(x.Ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []*phpvalue.Map
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		row, err := decodeRow(raw)
		if err != nil {
			return nil, err
		}
		found = append(found, row)
	}
	return found, rows.Err()
}
