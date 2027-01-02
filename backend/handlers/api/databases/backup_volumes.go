package databases

import (
	"context"
	"encoding/json"

	"app/internal/remote"
	"app/internal/sqltext"
)

// Storage can belong directly to a resource, or to one component of the
// requested service. Never match child IDs without their morph class.
const volumeSchedule = `
 WITH owners AS (
   SELECT $1::text AS model,$2::bigint AS id WHERE $1<>'App\Models\Service'
   UNION ALL SELECT 'App\Models\ServiceApplication',id FROM service_applications
     WHERE $1='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL
   UNION ALL SELECT 'App\Models\ServiceDatabase',id FROM service_databases
     WHERE $1='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL
 ), storage AS (
   SELECT v.id,v.uuid,'persistent' AS kind,'App\Models\LocalPersistentVolume' AS model
   FROM local_persistent_volumes v JOIN owners o ON o.id=v.resource_id AND o.model=v.resource_type WHERE v.uuid=$4
   UNION ALL
   SELECT v.id,v.uuid,'directory','App\Models\LocalFileVolume'
   FROM local_file_volumes v JOIN owners o ON o.id=v.resource_id AND o.model=v.resource_type WHERE v.uuid=$4
   ORDER BY kind DESC LIMIT 1
 )
 SELECT b.id,row_to_json(details)
 FROM storage v
 LEFT JOIN scheduled_volume_backups b ON b.backupable_id=v.id AND b.backupable_type=v.model AND b.team_id=$3
 LEFT JOIN s3_storages primary_s3 ON primary_s3.id=b.s3_storage_id AND primary_s3.team_id=b.team_id
 CROSS JOIN LATERAL (
    SELECT COALESCE((SELECT json_agg(s.uuid ORDER BY s.id IS DISTINCT FROM b.s3_storage_id,s.name,s.id)
       FROM scheduled_volume_backup_s3_storage m JOIN s3_storages s ON s.id=m.s3_storage_id AND s.team_id=b.team_id
       WHERE m.scheduled_volume_backup_id=b.id),
       CASE WHEN primary_s3.id IS NULL THEN '[]'::json ELSE json_build_array(primary_s3.uuid) END) AS uuids
 ) s3
 CROSS JOIN LATERAL (
   SELECT b.uuid,v.uuid AS storage_uuid,v.kind AS storage_type,b.frequency,b.enabled,b.save_s3,b.disable_local_backup,
     b.stop_during_backup,s3.uuids->>0 AS s3_storage_uuid,s3.uuids AS s3_storage_uuids,b.retention_amount_locally,
     b.retention_days_locally,b.retention_max_storage_locally::float8,b.retention_amount_s3,b.retention_days_s3,
     b.retention_max_storage_s3::float8,b.timeout,COALESCE(b.missing_backup_notification_days,0) AS missing_backup_notification_days
 ) details`

func volumeExecutions(ctx context.Context, db *sqltext.Tx, id int64, storage string, page pagination, sensitive bool) (any, error) {
	var uuid string
	var total int
	var records []byte
	err := db.QueryRowContext(ctx, `
 SELECT b.uuid,(SELECT count(*) FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=b.id),
   (SELECT COALESCE(json_agg(h),'[]') FROM (
     SELECT uuid,status,size,filename,s3_uploaded,local_storage_deleted,s3_storage_deleted,
        to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS"+00:00"') AS created_at,
        to_char(finished_at,'YYYY-MM-DD"T"HH24:MI:SS"+00:00"') AS finished_at,
        CASE WHEN $4 THEN message END AS message
     FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=b.id
     ORDER BY created_at DESC,id DESC LIMIT $2 OFFSET $3) h)
 FROM scheduled_volume_backups b WHERE b.id=$1`, id, page.limit, page.offset, sensitive).Scan(&uuid, &total, &records)
	if err != nil {
		return nil, err
	}
	var executions []map[string]json.RawMessage
	if err := json.Unmarshal(records, &executions); err != nil {
		return nil, err
	}
	for _, x := range executions {
		if !sensitive {
			delete(x, "message")
			continue
		}
		if string(x["message"]) == "null" {
			continue
		}
		var text string
		if err := json.Unmarshal(x["message"], &text); err != nil {
			return nil, err
		}
		x["message"], err = json.Marshal(remote.Redact(text, nil, nil))
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"uuid": uuid, "storage_uuid": storage, "message_included": sensitive, "executions": executions, "total": total, "page": page.number, "per_page": page.limit}, nil
}
