// Package databases reads backup schedules and history without accessing archives.
package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/apiwrite"
)

type backupOwner struct {
	id    int64
	model string
	team  int64
	// sensitive means that the caller can read the secrets of the resource.
	sensitive bool
}

type pagination struct {
	number, limit, offset int64
}

func parsePage(r *http.Request, volume bool) (pagination, *apipage.Validation) {
	limit, offset, failure := apipage.Pagination(r.URL.RawQuery)
	if volume && failure != nil {
		failure.Message = "Validation failed."
	}
	if volume && limit == 0 {
		limit = 50
	}
	page := pagination{number: 1, limit: limit, offset: offset}
	if limit > 0 {
		page.number += offset / limit
	}
	return page, failure
}

// ServeBackups gives the backup schedules or executions of a database or a storage. write reads the secret managers for the
// redaction of messages. It is nil when Go does not write.
func ServeBackups(w http.ResponseWriter, r *http.Request, db *sql.DB, write *apiwrite.Service, p access.Principal) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	reply := func(status int, v any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	fail := func(err error, missing string) {
		if errors.Is(err, sql.ErrNoRows) {
			reply(404, map[string]string{"message": missing})
		} else {
			reply(500, map[string]string{"message": "Server Error"})
		}
	}
	uuid, storage, backup := r.PathValue("uuid"), r.PathValue("storage_uuid"), r.PathValue("scheduled_backup_uuid")
	if backup == "0" {
		reply(400, map[string]string{"message": "Scheduled backup UUID is required."})
		return
	}
	if storage == "" && uuid == "0" && backup == "" {
		fail(sql.ErrNoRows, "UUID is required.")
		return
	}
	executions := strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), "/executions")
	var page pagination
	var invalid *apipage.Validation
	if storage != "" && executions {
		page, invalid = parsePage(r, true)
		if invalid != nil {
			reply(422, invalid)
			return
		}
	}
	ctx := r.Context()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		fail(err, "")
		return
	}
	defer tx.Rollback()
	res, err := lookupBackupOwner(ctx, tx, p, r.URL.Path, uuid)
	if err != nil {
		if storage != "" {
			fail(err, "Resource not found.")
		} else {
			fail(err, "Database not found.")
		}
		return
	}
	var body any
	switch {
	case storage != "":
		var id sql.NullInt64
		var schedule json.RawMessage
		err = tx.QueryRowContext(ctx, volumeSchedule, res.model, res.id, res.team, storage).Scan(&id, &schedule)
		if err != nil {
			fail(err, "Storage not found.")
			return
		}
		if !id.Valid {
			fail(sql.ErrNoRows, "Storage backup schedule not found.")
			return
		}
		body = schedule
		if executions {
			body, err = volumeExecutions(ctx, tx, id.Int64, storage, page, p.Sensitive)
		}
	case backup != "":
		var id int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM scheduled_database_backups
 WHERE database_type=$1 AND database_id=$2 AND team_id=$3 AND uuid=$4`, res.model, res.id, res.team, backup).Scan(&id)
		if err != nil {
			fail(err, "Backup configuration not found.")
			return
		}
		page, invalid = parsePage(r, false)
		if invalid != nil {
			reply(422, invalid)
			return
		}
		var total int
		body, total, err = databaseExecutions(ctx, tx, write, res, id, page)
		if err == nil && page.limit != 0 {
			w.Header().Set("X-Total-Count", strconv.Itoa(total))
		}
	default:
		var raw []byte
		var schedules []map[string]json.RawMessage
		err = tx.QueryRowContext(ctx, databaseSchedules, res.model, res.id, res.team).Scan(&raw)
		if err == nil {
			err = json.Unmarshal(raw, &schedules)
		}
		if err == nil {
			err = redactNested(ctx, tx, write, BackupDatabase{Model: res.model, ID: res.id, Sensitive: res.sensitive}, "executions", schedules)
		}
		body = schedules
	}
	if err != nil {
		fail(err, "Backup configuration not found.")
		return
	}
	reply(200, body)
}

// Keep polymorphic IDs paired with their resource type, even if a service,
// standalone database, and application share the same numeric ID.
func lookupBackupOwner(ctx context.Context, db *sql.Tx, p access.Principal, path, uuid string) (backupOwner, error) {
	query := standaloneDatabases
	switch {
	case strings.HasPrefix(path, "/api/v1/applications/"):
		query = `SELECT id, 'App\Models\Application' AS model, environment_id FROM applications WHERE uuid=$1 AND deleted_at IS NULL`
	case strings.HasPrefix(path, "/api/v1/services/"):
		query = `SELECT id, 'App\Models\Service' AS model, environment_id FROM services WHERE uuid=$1 AND deleted_at IS NULL`
	}
	var project, env string
	res := backupOwner{team: p.TeamID}
	err := db.QueryRowContext(ctx, `SELECT r.id,r.model,p.uuid,e.uuid FROM (`+query+`) r
 JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$2 LIMIT 1`, uuid, p.TeamID).Scan(&res.id, &res.model, &project, &env)
	if err == nil && !p.CanReadResource(project, env, uuid) {
		err = sql.ErrNoRows
	}
	res.sensitive = p.CanReadResourceSecrets(project, env, uuid)
	return res, err
}

const standaloneDatabases = `
 SELECT id,'App\Models\StandalonePostgresql' AS model,environment_id FROM standalone_postgresqls WHERE uuid=$1 AND deleted_at IS NULL AND id<>0
 UNION ALL SELECT id,'App\Models\StandaloneRedis',environment_id FROM standalone_redis WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneMongodb',environment_id FROM standalone_mongodbs WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneMysql',environment_id FROM standalone_mysqls WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneMariadb',environment_id FROM standalone_mariadbs WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneKeydb',environment_id FROM standalone_keydbs WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneDragonfly',environment_id FROM standalone_dragonflies WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneClickhouse',environment_id FROM standalone_clickhouses WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneInfluxdb',environment_id FROM standalone_influxdbs WHERE uuid=$1 AND deleted_at IS NULL
 UNION ALL SELECT id,'App\Models\StandaloneSqlite',environment_id FROM standalone_sqlites WHERE uuid=$1 AND deleted_at IS NULL`
