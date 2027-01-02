package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/sqltext"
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

func failBackups(w http.ResponseWriter, err error, missing string) {
	if errors.Is(err, sql.ErrNoRows) {
		apipage.Message(w, 404, missing)
	} else {
		apipage.Failed(w)
	}
}

// openBackups starts the transaction of a read and finds the resource of the route, which is an "application", "database" or "service".
// It answers the request itself when that fails.
func openBackups(c *api.Context, kind, missing string) (*sqltext.Tx, backupOwner, bool) {
	ctx := c.R.Context()
	tx, err := c.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		failBackups(c.W, err, "")
		return nil, backupOwner{}, false
	}
	owner, err := lookupBackupOwner(ctx, tx, c.P, kind, c.R.PathValue("uuid"))
	if err != nil {
		failBackups(c.W, err, missing)
		tx.Rollback()
		return nil, backupOwner{}, false
	}
	return tx, owner, true
}

// Backups lists the backup schedules of a database. The write service reads the secret managers for the redaction of messages. It is nil
// when Go does not write.
func Backups(c *api.Context) {
	if c.R.PathValue("uuid") == "0" {
		failBackups(c.W, sql.ErrNoRows, "UUID is required.")
		return
	}
	tx, owner, ok := openBackups(c, "database", "Database not found.")
	if !ok {
		return
	}
	defer tx.Rollback()
	ctx := c.R.Context()
	var raw []byte
	var schedules []map[string]json.RawMessage
	err := tx.QueryRowContext(ctx, databaseSchedules, owner.model, owner.id, owner.team).Scan(&raw)
	if err == nil {
		err = json.Unmarshal(raw, &schedules)
	}
	if err == nil {
		err = redactNested(ctx, tx, c.Write, BackupDatabase{Model: owner.model, ID: owner.id, Sensitive: owner.sensitive}, "executions", schedules)
	}
	if err != nil {
		failBackups(c.W, err, "Backup configuration not found.")
		return
	}
	apipage.Write(c.W, 200, schedules)
}

// BackupExecutions lists the executions of a backup schedule of a database.
func BackupExecutions(c *api.Context) {
	backup := c.R.PathValue("scheduled_backup_uuid")
	if backup == "0" {
		apipage.Message(c.W, 400, "Scheduled backup UUID is required.")
		return
	}
	tx, owner, ok := openBackups(c, "database", "Database not found.")
	if !ok {
		return
	}
	defer tx.Rollback()
	ctx := c.R.Context()
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM scheduled_database_backups
 WHERE database_type=$1 AND database_id=$2 AND team_id=$3 AND uuid=$4`, owner.model, owner.id, owner.team, backup).Scan(&id)
	if err != nil {
		failBackups(c.W, err, "Backup configuration not found.")
		return
	}
	page, invalid := parsePage(c.R, false)
	if invalid != nil {
		apipage.Write(c.W, 422, invalid)
		return
	}
	body, total, err := databaseExecutions(ctx, tx, c.Write, owner, id, page)
	if err == nil && page.limit != 0 {
		c.W.Header().Set("X-Total-Count", strconv.Itoa(total))
	}
	if err != nil {
		failBackups(c.W, err, "Backup configuration not found.")
		return
	}
	apipage.Write(c.W, 200, body)
}

// ApplicationStorageBackup gives the backup schedule of a storage of an application.
func ApplicationStorageBackup(c *api.Context) { storageBackup(c, "application") }

// DatabaseStorageBackup gives the backup schedule of a storage of a database.
func DatabaseStorageBackup(c *api.Context) { storageBackup(c, "database") }

// ServiceStorageBackup gives the backup schedule of a storage of a service.
func ServiceStorageBackup(c *api.Context) { storageBackup(c, "service") }

// ApplicationStorageBackupExecutions lists the backup executions of a storage of an application.
func ApplicationStorageBackupExecutions(c *api.Context) { storageBackupExecutions(c, "application") }

// DatabaseStorageBackupExecutions lists the backup executions of a storage of a database.
func DatabaseStorageBackupExecutions(c *api.Context) { storageBackupExecutions(c, "database") }

// ServiceStorageBackupExecutions lists the backup executions of a storage of a service.
func ServiceStorageBackupExecutions(c *api.Context) { storageBackupExecutions(c, "service") }

func storageBackup(c *api.Context, kind string) {
	tx, owner, ok := openBackups(c, kind, "Resource not found.")
	if !ok {
		return
	}
	defer tx.Rollback()
	if _, schedule, ok := findVolumeSchedule(c, tx, owner); ok {
		apipage.Write(c.W, 200, schedule)
	}
}

func storageBackupExecutions(c *api.Context, kind string) {
	page, invalid := parsePage(c.R, true)
	if invalid != nil {
		apipage.Write(c.W, 422, invalid)
		return
	}
	tx, owner, ok := openBackups(c, kind, "Resource not found.")
	if !ok {
		return
	}
	defer tx.Rollback()
	id, _, ok := findVolumeSchedule(c, tx, owner)
	if !ok {
		return
	}
	body, err := volumeExecutions(c.R.Context(), tx, id, c.R.PathValue("storage_uuid"), page, c.P.Sensitive)
	if err != nil {
		failBackups(c.W, err, "Backup configuration not found.")
		return
	}
	apipage.Write(c.W, 200, body)
}

// findVolumeSchedule answers the request itself when the storage has no schedule.
func findVolumeSchedule(c *api.Context, tx *sqltext.Tx, owner backupOwner) (int64, json.RawMessage, bool) {
	var id sql.NullInt64
	var schedule json.RawMessage
	err := tx.QueryRowContext(c.R.Context(), volumeSchedule, owner.model, owner.id, owner.team, c.R.PathValue("storage_uuid")).Scan(&id, &schedule)
	if err != nil {
		failBackups(c.W, err, "Storage not found.")
		return 0, nil, false
	}
	if !id.Valid {
		failBackups(c.W, sql.ErrNoRows, "Storage backup schedule not found.")
		return 0, nil, false
	}
	return id.Int64, schedule, true
}

// Keep polymorphic IDs paired with their resource type, even if a service,
// standalone database, and application share the same numeric ID.
func lookupBackupOwner(ctx context.Context, db *sqltext.Tx, p access.Principal, kind, uuid string) (backupOwner, error) {
	query := sqltext.SQL(standaloneDatabases)
	switch kind {
	case "application":
		query = `SELECT id, 'App\Models\Application' AS model, environment_id FROM applications WHERE uuid=$1 AND deleted_at IS NULL`
	case "service":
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
