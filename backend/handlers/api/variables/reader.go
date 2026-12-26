package variables

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"app/internal/compose"
)

// The morph discriminator matters because every engine has its own ID space.
var databaseTypes = []struct{ table, model string }{
	{"standalone_postgresqls", "StandalonePostgresql"},
	{"standalone_redis", "StandaloneRedis"},
	{"standalone_mongodbs", "StandaloneMongodb"},
	{"standalone_mysqls", "StandaloneMysql"},
	{"standalone_mariadbs", "StandaloneMariadb"},
	{"standalone_keydbs", "StandaloneKeydb"},
	{"standalone_dragonflies", "StandaloneDragonfly"},
	{"standalone_clickhouses", "StandaloneClickhouse"},
	{"standalone_influxdbs", "StandaloneInfluxdb"},
	{"standalone_sqlites", "StandaloneSqlite"},
}

func databaseParents() string {
	var selects []string
	for _, db := range databaseTypes {
		query := `SELECT id,environment_id,'App\Models\` + db.model + `' AS model,destination_type,destination_id,NULL::bigint AS server_id,false AS archive,NULL::text AS compose
   FROM ` + db.table + ` WHERE uuid=$1 AND deleted_at IS NULL`
		if db.model == "StandalonePostgresql" {
			query += " AND id<>0"
		}
		selects = append(selects, query)
	}
	return strings.Join(selects, " UNION ALL ")
}

var parents = map[string]string{
	"application": `SELECT id,environment_id,'App\Models\Application' AS model,destination_type,destination_id,NULL::bigint AS server_id,is_archive_source AS archive,
 CASE WHEN build_pack='dockercompose' AND NOT EXISTS(SELECT 1 FROM application_settings WHERE application_id=applications.id AND is_raw_compose_deployment_enabled) THEN docker_compose_raw END AS compose
 FROM applications WHERE uuid=$1 AND deleted_at IS NULL`,
	"service": `SELECT id,environment_id,'App\Models\Service' AS model,destination_type,destination_id,server_id,false AS archive,docker_compose_raw AS compose
 FROM services WHERE uuid=$1 AND deleted_at IS NULL`,
	"database": databaseParents(),
}

type parent struct {
	model, project, environment  string
	id, projectID, environmentID int64
	serverID                     *int64
	archive                      bool
	// compose is the Compose file that Coolify parses, or empty.
	compose string
}

func (q *reader) lookup(kind, uuid string) (parent, error) {
	var target parent
	source, ok := parents[kind]
	if !ok {
		return target, errDenied
	}
	err := q.tx.QueryRowContext(q.ctx, `
 SELECT r.id,r.model,p.id,p.uuid,e.id,e.uuid,s.id,r.archive,COALESCE(r.compose,'')
 FROM (`+source+`) r
 JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers sw ON sw.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
 LEFT JOIN servers s ON s.id=COALESCE(r.server_id,d.server_id,sw.server_id) AND s.team_id=p.team_id AND s.deleted_at IS NULL
 WHERE p.team_id=$2 LIMIT 1`, uuid, q.user.TeamID).Scan(&target.id, &target.model, &target.projectID, &target.project, &target.environmentID, &target.environment, &target.serverID, &target.archive, &target.compose)
	if err != nil {
		return target, err
	}
	if !q.user.CanReadResource(target.project, target.environment, uuid) {
		return target, sql.ErrNoRows
	}
	if kind == "service" && !q.user.CanManageEnvironment(target.project, target.environment, uuid) {
		return target, errDenied
	}
	if target.archive {
		return target, errArchive
	}
	return target, nil
}

type variable struct {
	item      map[string]any
	encrypted *string
	legacy    bool
}

func (q *reader) variables(target parent, sortByPreview bool, reveal bool) ([]variable, error) {
	// Public metadata is an allowlist. Neither the ciphertext nor morph keys
	// can be serialized accidentally when a new column is added.
	rows, err := q.tx.QueryContext(q.ctx, `
 SELECT row_to_json(fields), CASE WHEN ($3 AND NOT v.is_shown_once) OR v.is_required THEN v.value END,
 v.uses_legacy_escaping
 FROM environment_variables v
 CROSS JOIN LATERAL (SELECT uuid,key,comment,is_shown_once,is_preview,is_multiline,
 is_literal,is_runtime,is_buildtime,is_required,is_shared,version,"order",
 preserve_compose_null,is_production_value_copy,compose_services,config_meta,`+timestamps+`) fields
 WHERE v.resourceable_id=$1 AND v.resourceable_type=$2
 ORDER BY CASE WHEN $4 THEN v.is_preview END,v.id`, target.id, target.model, reveal, sortByPreview)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []variable
	for rows.Next() {
		var raw []byte
		var v variable
		if err := rows.Scan(&raw, &v.encrypted, &v.legacy); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &v.item); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (q *reader) resource(kind, uuid string) ([]map[string]any, error) {
	target, err := q.lookup(kind, uuid)
	if err != nil {
		return nil, err
	}
	reveal := q.user.CanReadResourceSecrets(target.project, target.environment, uuid)
	values, err := q.variables(target, kind == "application", reveal)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(values))
	refs := make(map[string]*string)
	storedKeys := compose.StoredValueKeys(target.compose)
	for _, v := range values {
		item := v.item
		key, _ := item["key"].(string)
		item["is_buildpack_control"] = strings.HasPrefix(key, "NIXPACKS_") || strings.HasPrefix(key, "RAILPACK_")
		item["is_coolify"] = strings.HasPrefix(key, "SERVICE_")
		show := reveal && item["is_shown_once"] == false
		if show {
			item["value"], item["real_value"] = nil, nil
		}
		var resolved string
		if v.encrypted != nil && *v.encrypted != "" {
			value, err := q.decrypt(*v.encrypted, false)
			if err != nil {
				return nil, err
			}
			value = trimLines(value)
			resolved = value
			if show {
				resolved, err = q.resolve(target, value, refs)
				if err != nil {
					return nil, err
				}
				resolved = displayValue(value, resolved, v.legacy && !slices.Contains(storedKeys, key), item["is_literal"] == true || item["is_multiline"] == true, kind == "database")
				item["value"], item["real_value"] = value, resolved
			}
		}
		item["is_really_required"] = item["is_required"] == true && resolved == ""
		items = append(items, item)
	}
	return items, nil
}

// Locked shared variables and variables outside the grant retain their literal
// references. Do not fetch a referenced secret until its scope is authorized.
func (q *reader) resolve(t parent, text string, cache map[string]*string) (string, error) {
	for _, match := range reference.FindAllStringSubmatch(text, -1) {
		raw, kind, key := match[0], match[1], match[2]
		var id int64
		switch kind {
		case "team":
			if !q.user.ServerSensitive {
				continue
			}
			id = q.user.TeamID
		case "server":
			if !q.user.ServerSensitive || t.serverID == nil {
				continue
			}
			id = *t.serverID
		case "project":
			if !q.user.CanReadProject(t.project) {
				continue
			}
			id = t.projectID
		case "environment":
			if !q.user.CanReadEnvironment(t.project, t.environment) {
				continue
			}
			id = t.environmentID
		default:
			continue
		}
		ref := kind + "." + key
		value, ok := cache[ref]
		if !ok {
			var encrypted *string
			var locked bool
			err := q.tx.QueryRowContext(q.ctx, `SELECT is_shown_once,CASE WHEN NOT is_shown_once THEN value END FROM shared_environment_variables
    WHERE team_id=$1 AND type=$2 AND key=$3 AND `+kind+`_id=$4 ORDER BY id LIMIT 1`, q.user.TeamID, kind, key, id).Scan(&locked, &encrypted)
			if err == sql.ErrNoRows || (err == nil && locked) {
				cache[ref] = nil
				continue
			}
			if err != nil {
				return "", err
			}
			value = new(string)
			if encrypted != nil {
				*value, err = q.decrypt(*encrypted, true)
				if err != nil {
					return "", err
				}
			}
			cache[ref] = value
		}
		if value != nil {
			text = strings.ReplaceAll(text, raw, *value)
		}
	}
	return text, nil
}
