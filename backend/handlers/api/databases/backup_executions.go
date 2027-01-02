package databases

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/redaction"
	"app/internal/sqltext"
)

// The API casts legacy size (a text column) to an integer. It never includes
// worker_host. Callers pass every message through redactMessages.
const dbSize = `CASE WHEN x.size IS NULL THEN NULL ELSE
    COALESCE(substring(trim(x.size) FROM '^[+-]?[0-9]+')::numeric,0) END AS size`

const dbHistory = `SELECT x.message,x.id,x.uuid,x.status,` + dbSize + `,x.filename,x.scheduled_database_backup_id,
   to_char(x.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
   to_char(x.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at,
   x.database_name,to_char(x.finished_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS finished_at,
   x.local_storage_deleted,x.s3_storage_deleted,x.s3_uploaded
 FROM scheduled_database_backup_executions x WHERE x.scheduled_database_backup_id=b.id
 ORDER BY x.created_at DESC,x.id DESC`

const dbConfigFields = `
 SELECT b.id,b.description,b.uuid,b.enabled,b.save_s3,b.frequency,b.database_backup_retention_amount_locally,
   b.database_type,b.database_id,b.s3_storage_id,b.team_id,
   to_char(b.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
   to_char(b.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at,
   b.databases_to_backup,b.dump_all,b.database_backup_retention_days_locally,
   b.database_backup_retention_max_storage_locally::float8 AS database_backup_retention_max_storage_locally,b.database_backup_retention_amount_s3,
   b.database_backup_retention_days_s3,b.database_backup_retention_max_storage_s3::float8 AS database_backup_retention_max_storage_s3,
   b.timeout,b.disable_local_backup,b.missing_backup_notification_days,
   to_char(b.last_execution_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS last_execution_at,
   primary_s3.uuid AS s3_storage_uuid,
   COALESCE((SELECT json_agg(s.uuid ORDER BY s.id IS DISTINCT FROM b.s3_storage_id,m.id)
     FROM scheduled_database_backup_s3_storage m JOIN s3_storages s ON s.id=m.s3_storage_id AND s.team_id=b.team_id
     WHERE m.scheduled_database_backup_id=b.id),
     CASE WHEN primary_s3.id IS NULL THEN '[]'::json ELSE json_build_array(primary_s3.uuid) END) AS s3_storage_uuids,`

const dbFrom = `
 FROM scheduled_database_backups b
 LEFT JOIN s3_storages primary_s3 ON primary_s3.id=b.s3_storage_id AND primary_s3.team_id=b.team_id`

const databaseSchedules = `
 SELECT COALESCE(json_agg(s ORDER BY s.created_at DESC,s.id DESC),'[]') FROM (` + dbConfigFields + `
    (SELECT COALESCE(json_agg(h),'[]') FROM (` + dbHistory + `) h) AS executions` + dbFrom + `
 WHERE b.database_type=$1 AND b.database_id=$2 AND b.team_id=$3) s`

// redactMessages hides the messages of a database that the caller cannot read, or whose secrets are unknown. Without
// the write service, the secrets of a secret manager are unknown.
func redactMessages(ctx context.Context, db redaction.Queryer, write *apiwrite.Service, model string, id int64, sensitive bool, executions []map[string]json.RawMessage) error {
	var secrets *redaction.Secrets
	for _, execution := range executions {
		var message *string
		if err := json.Unmarshal(execution["message"], &message); err != nil {
			return err
		}
		if message == nil || !sensitive {
			execution["message"] = json.RawMessage("null")
			continue
		}
		if secrets == nil {
			secrets = &redaction.Secrets{}
			resource, err := redaction.Load(ctx, db, model, id)
			if err == nil {
				*secrets, err = resource.LogSecretsWith(redaction.LogOptions{})
			}
			if errors.Is(err, redaction.ErrRemoteSecrets) && write != nil {
				*secrets, err = redaction.LogSecrets(ctx, write, model, id, redaction.LogOptions{})
			}
			// PHP hides the message too when it cannot find what to redact.
			sensitive = err == nil
		}
		execution["message"] = json.RawMessage("null")
		if sensitive {
			encoded, err := json.Marshal(secrets.Redact(*message))
			if err != nil {
				return err
			}
			execution["message"] = encoded
		}
	}
	return nil
}

// BackupDatabase is a standalone database whose backups the caller can see. Its model is the morph class.
type BackupDatabase struct {
	Model     string
	ID        int64
	Sensitive bool
}

// LatestBackups supplies backup_configs to an authorized database list. Each key pairs
// the full Eloquent morph class and ID, since separate engines reuse numeric IDs.
func LatestBackups(ctx context.Context, db *sqltext.DB, write *apiwrite.Service, p access.Principal, databases []BackupDatabase) (map[string]any, error) {
	configs := make(map[string]any)
	if len(databases) == 0 {
		return configs, nil
	}
	ids := make([]int64, len(databases))
	for i, database := range databases {
		ids[i] = database.ID
	}
	rows, err := db.QueryContext(ctx, `
 SELECT s.database_type||':'||s.database_id::text,json_agg(s ORDER BY s.created_at DESC,s.id DESC)
 FROM (`+dbConfigFields+`
    (SELECT row_to_json(h) FROM (`+dbHistory+` LIMIT 1) h) AS latest_log`+dbFrom+`
 WHERE b.database_id=ANY($1::bigint[]) AND b.team_id=$2) s GROUP BY s.database_type,s.database_id`, ids, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	saved := make(map[string][]map[string]json.RawMessage)
	for rows.Next() {
		var key string
		var item []byte
		if err := rows.Scan(&key, &item); err != nil {
			return nil, err
		}
		var schedules []map[string]json.RawMessage
		if err := json.Unmarshal(item, &schedules); err != nil {
			return nil, err
		}
		saved[key] = schedules
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, database := range databases {
		key := database.Model + ":" + strconv.FormatInt(database.ID, 10)
		schedules, ok := saved[key]
		if !ok {
			continue
		}
		if err := redactNested(ctx, db, write, database, "latest_log", schedules); err != nil {
			return nil, err
		}
		configs[key] = schedules
	}
	return configs, nil
}

// redactNested redacts the latest log or the executions inside each schedule.
func redactNested(ctx context.Context, db redaction.Queryer, write *apiwrite.Service, database BackupDatabase, field string, schedules []map[string]json.RawMessage) error {
	var all []map[string]json.RawMessage
	nested := make([][]map[string]json.RawMessage, len(schedules))
	for i, schedule := range schedules {
		raw := schedule[field]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if raw[0] != '[' {
			raw = slices.Concat([]byte("["), raw, []byte("]"))
		}
		if err := json.Unmarshal(raw, &nested[i]); err != nil {
			return err
		}
		all = append(all, nested[i]...)
	}
	if err := redactMessages(ctx, db, write, database.Model, database.ID, database.Sensitive, all); err != nil {
		return err
	}
	for i, schedule := range schedules {
		if len(nested[i]) == 0 {
			continue
		}
		var value any = nested[i]
		if schedule[field][0] != '[' {
			value = nested[i][0]
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		schedule[field] = encoded
	}
	return nil
}

func databaseExecutions(ctx context.Context, db *sqltext.Tx, write *apiwrite.Service, res backupOwner, id int64, page pagination) ([]map[string]json.RawMessage, int, error) {
	var raw []byte
	var total int
	err := db.QueryRowContext(ctx, `
 SELECT (SELECT count(*) FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1),
        COALESCE(json_agg(h),'[]')
 FROM (SELECT x.uuid,x.filename,`+dbSize+`,
        to_char(x.created_at,'YYYY-MM-DD"T"HH24:MI:SS"+00:00"') AS created_at,
        x.message,x.status
 FROM scheduled_database_backup_executions x WHERE x.scheduled_database_backup_id=$1
 ORDER BY x.created_at DESC,x.id DESC LIMIT NULLIF($2::bigint,0) OFFSET $3) h`, id, page.limit, page.offset).Scan(&total, &raw)
	if err != nil {
		return nil, 0, err
	}
	var executions []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &executions); err != nil {
		return nil, 0, err
	}
	return executions, total, redactMessages(ctx, db, write, res.model, res.id, res.sensitive, executions)
}
