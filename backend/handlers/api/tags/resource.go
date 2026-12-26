package tags

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"

	"app/internal/access"
	"app/internal/apipage"
)

// The taggable ID is unique only within its model. Match the database
// lookup order in STANDALONE_DATABASE_MODELS and exclude the instance DB.
const databaseTags = `
 SELECT 1 AS pos, 'StandalonePostgresql' AS model, id, uuid, environment_id FROM standalone_postgresqls WHERE deleted_at IS NULL AND id<>0
 UNION ALL SELECT 2,'StandaloneRedis',id,uuid,environment_id FROM standalone_redis WHERE deleted_at IS NULL
 UNION ALL SELECT 3,'StandaloneMongodb',id,uuid,environment_id FROM standalone_mongodbs WHERE deleted_at IS NULL
 UNION ALL SELECT 4,'StandaloneMysql',id,uuid,environment_id FROM standalone_mysqls WHERE deleted_at IS NULL
 UNION ALL SELECT 5,'StandaloneMariadb',id,uuid,environment_id FROM standalone_mariadbs WHERE deleted_at IS NULL
 UNION ALL SELECT 6,'StandaloneKeydb',id,uuid,environment_id FROM standalone_keydbs WHERE deleted_at IS NULL
 UNION ALL SELECT 7,'StandaloneDragonfly',id,uuid,environment_id FROM standalone_dragonflies WHERE deleted_at IS NULL
 UNION ALL SELECT 8,'StandaloneClickhouse',id,uuid,environment_id FROM standalone_clickhouses WHERE deleted_at IS NULL
 UNION ALL SELECT 9,'StandaloneInfluxdb',id,uuid,environment_id FROM standalone_influxdbs WHERE deleted_at IS NULL
 UNION ALL SELECT 10,'StandaloneSqlite',id,uuid,environment_id FROM standalone_sqlites WHERE deleted_at IS NULL`

func OfResource(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	section, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	var source, missing string
	switch section {
	case "applications":
		source = `SELECT 1 AS pos, 'Application' AS model, id, uuid, environment_id FROM applications WHERE deleted_at IS NULL`
		missing = "Application not found."
	case "services":
		source = `SELECT 1 AS pos, 'Service' AS model, id, uuid, environment_id FROM services WHERE deleted_at IS NULL`
		missing = "Service not found."
	case "databases":
		source = databaseTags
		missing = "Database not found."
	default:
		http.NotFound(w, r)
		return
	}

	// Only the static SELECT above varies. Verify the owner of the resource
	// and the tag independently, even if an old pivot links unrelated teams.
	query := `
 SELECT p.uuid,e.uuid,r.uuid,
   COALESCE((SELECT json_agg(json_build_object(
      'uuid',t.uuid,'name',t.name,
      'created_at',to_char(t.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
      'updated_at',to_char(t.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')) ORDER BY t.id)
    FROM taggables g JOIN tags t ON t.id=g.tag_id
    WHERE g.taggable_type='App\Models\'||r.model AND g.taggable_id=r.id AND t.team_id=p.team_id), '[]'::json)
 FROM (` + source + `) r
 JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id
 JOIN team_user m ON m.team_id=p.team_id AND m.user_id=$3
 WHERE p.team_id=$1 AND r.uuid=$2
 ORDER BY r.pos LIMIT 1`
	var project, environment, uuid string
	var tags json.RawMessage
	err := db.QueryRowContext(r.Context(), query, p.TeamID, r.PathValue("uuid"), p.UserID).Scan(&project, &environment, &uuid, &tags)
	if err == nil && !p.CanReadResource(project, environment, uuid) {
		err = sql.ErrNoRows
	}
	apipage.Reply(w, tags, err, missing)
}
