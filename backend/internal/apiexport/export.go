// Package apiexport builds the coolify.json file of an environment from the database.
package apiexport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/cryptreader"
	"app/internal/phpvalue"

	"go.laravel.com/crypt"
)

const schemaURL = "https://cdn.coollabs.io/coolify/schemas/coolify.v1.json"

type Handler struct {
	DB *sql.DB
	// Root is the directory of the PHP application, which has the service templates.
	Root string
}

type scope struct {
	environment                           int64
	name, environmentUUID, projectUUID    string
	mode, branch, linkServer, linkNetwork sql.NullString
}

// Environment exports every resource of an environment.
func (h Handler) Environment(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.serve(w, r, p, "e.uuid=$2", "", "Environment not found.")
}

// Application exports one application.
func (h Handler) Application(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.serve(w, r, p, "e.id=(SELECT environment_id FROM applications WHERE uuid=$2 AND deleted_at IS NULL)", r.PathValue("uuid"), "Application not found.")
}

func (h Handler) serve(w http.ResponseWriter, r *http.Request, p access.Principal, where, only, missing string) {
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	message := func(status int, text string) { reply(status, map[string]string{"message": text}) }
	tx, err := h.DB.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		message(500, "Server Error")
		return
	}
	defer tx.Rollback()
	// The link names the server that resources use when the file does not name one.
	var s scope
	err = s.read(r.Context(), tx, p.TeamID, where, r.PathValue("uuid"))
	visible := err == nil && (only == "" && p.CanReadEnvironment(s.projectUUID, s.environmentUUID) ||
		only != "" && p.CanReadResource(s.projectUUID, s.environmentUUID, only))
	switch {
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		message(500, "Server Error")
		return
	case !visible:
		message(404, missing)
		return
	case !p.Sensitive:
		message(403, "Exporting needs the read:sensitive ability.")
		return
	}
	enc, err := cryptreader.New()
	if err != nil {
		message(500, "Server Error")
		return
	}
	x := exporter{ctx: r.Context(), tx: tx, crypt: enc, root: h.Root}
	file, err := x.export(s, p, only)
	if err != nil {
		message(500, "Server Error")
		return
	}
	reply(200, file)
}

func (s *scope) read(ctx context.Context, tx *sql.Tx, team int64, where string, value any) error {
	return tx.QueryRowContext(ctx, `
 SELECT e.id,e.name,e.uuid,p.uuid,l.mode,l.branch,s.name,
 CASE WHEN COALESCE(d.server_id,w.server_id)=s.id AND `+destinationCount("s.id")+`>1 THEN COALESCE(d.network,w.network) END
 FROM environments e JOIN projects p ON p.id=e.project_id
 LEFT JOIN environment_config_links l ON l.environment_id=e.id
 LEFT JOIN servers s ON s.id=l.read_server_id AND s.deleted_at IS NULL
 LEFT JOIN standalone_dockers d ON d.id=l.destination_id AND l.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=l.destination_id AND l.destination_type='App\Models\SwarmDocker'
 WHERE p.team_id=$1 AND `+where, team, value).Scan(&s.environment, &s.name, &s.environmentUUID, &s.projectUUID, &s.mode, &s.branch, &s.linkServer, &s.linkNetwork)
}

func destinationCount(server string) string {
	return `((SELECT count(*) FROM standalone_dockers x WHERE x.server_id=` + server + `)+(SELECT count(*) FROM swarm_dockers x WHERE x.server_id=` + server + `))`
}

type exporter struct {
	ctx   context.Context
	tx    *sql.Tx
	crypt *crypt.Encrypter
	root  string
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

func (x exporter) export(s scope, p access.Principal, only string) (*phpvalue.Map, error) {
	var resources []resource
	taken := map[string]bool{}
	for _, k := range kinds {
		found, err := x.resources(k, s.environment)
		if err != nil {
			return nil, err
		}
		for _, r := range found {
			if !p.CanReadResource(s.projectUUID, s.environmentUUID, r.uuid) {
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

func (x exporter) resources(k kind, environment int64) ([]resource, error) {
	rows, err := x.tx.QueryContext(x.ctx, `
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
func (x exporter) rows(query string, args ...any) ([]*phpvalue.Map, error) {
	rows, err := x.tx.QueryContext(x.ctx, query, args...)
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
