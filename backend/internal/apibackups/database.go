package apibackups

import (
	"context"
	"database/sql"
	"encoding/json"

	"app/internal/access"
)

// The API casts legacy size (a text column) to an integer. It never includes
// worker_host. Until database and environment log redaction is available,
// follow the PHP fallback for unavailable redaction secrets: hide the message.
const dbSize = `CASE WHEN x.size IS NULL THEN NULL ELSE
    COALESCE(substring(trim(x.size) FROM '^[+-]?[0-9]+')::numeric,0) END AS size`

const dbHistory = `SELECT NULL::text AS message,x.id,x.uuid,x.status,` + dbSize + `,x.filename,x.scheduled_database_backup_id,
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
   b.database_backup_retention_max_storage_locally::float8,b.database_backup_retention_amount_s3,
   b.database_backup_retention_days_s3,b.database_backup_retention_max_storage_s3::float8,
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

// Latest supplies backup_configs to an authorized database list. Each key pairs
// the full Eloquent morph class and ID, since separate engines reuse numeric IDs.
func Latest(ctx context.Context, db *sql.DB, p access.Principal, ids []int64) (map[string]json.RawMessage, error) {
	configs := make(map[string]json.RawMessage)
	if len(ids) == 0 {
		return configs, nil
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
	for rows.Next() {
		var key string
		var item json.RawMessage
		if err := rows.Scan(&key, &item); err != nil {
			return nil, err
		}
		configs[key] = item
	}
	return configs, rows.Err()
}

func databaseExecutions(ctx context.Context, db *sql.Tx, id int64, page pagination) (json.RawMessage, int, error) {
	var result json.RawMessage
	var total int
	err := db.QueryRowContext(ctx, `
 SELECT (SELECT count(*) FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1),
        COALESCE(json_agg(h),'[]')
 FROM (SELECT x.uuid,x.filename,`+dbSize+`,
        to_char(x.created_at,'YYYY-MM-DD"T"HH24:MI:SS"+00:00"') AS created_at,
        NULL::text AS message,x.status
 FROM scheduled_database_backup_executions x WHERE x.scheduled_database_backup_id=$1
 ORDER BY x.created_at DESC,x.id DESC LIMIT NULLIF($2::bigint,0) OFFSET $3) h`, id, page.limit, page.offset).Scan(&total, &result)
	if err != nil {
		return nil, 0, err
	}
	return result, total, nil
}
