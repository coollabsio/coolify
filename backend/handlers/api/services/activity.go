package services

import (
	"context"
	"database/sql"
	"strconv"

	"app/internal/access"
	"app/internal/apiview"
	"app/internal/redaction"
	"app/internal/sqltext"
)

// Activity and import status are local reads. The output of an import also needs
// the update permission on the service.
func activity(ctx context.Context, db *sqltext.DB, p access.Principal, s apiview.ServiceRecord, activityID, databaseUUID string) (apiview.ServiceItem, error) {
	id, err := strconv.ParseInt(activityID, 10, 64)
	if err != nil || id < 0 {
		return nil, sql.ErrNoRows
	}
	var raw []byte
	var log string
	err = db.QueryRowContext(ctx, `
 SELECT row_to_json(item),(SELECT COALESCE(description,'') FROM activity_log WHERE id=item.id) FROM (
 SELECT a.id, a.properties->'status' AS status,a.properties->'exitCode' AS exit_code,
 NULL::text AS output,
 to_char(a.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(a.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at,
 CASE WHEN a.properties->>'status' IN ('finished','error','killed','cancelled','closed')
 THEN to_char(a.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') END AS finished_at
 FROM activity_log a JOIN services s ON s.id=$3 AND s.deleted_at IS NULL
 JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id
 WHERE a.id=$1 AND p.team_id=$2 AND a.properties->>'team_id'=$2::bigint::text
 AND (($4='' AND a.properties->>'type_uuid'=s.uuid)
 OR ($4<>'' AND a.properties->>'type_uuid'=$4 AND a.properties->>'operation'='database_import'
 AND EXISTS(SELECT 1 FROM service_databases d WHERE d.service_id=s.id AND d.uuid=$4
 AND d.application_id IS NULL AND d.deleted_at IS NULL)))
 ) item`, id, p.TeamID, s.ID, databaseUUID).Scan(&raw, &log)
	if err != nil {
		return nil, err
	}
	item, err := apiview.DecodeServiceItem(raw)
	if err != nil {
		return nil, err
	}
	readable := p.Sensitive
	if databaseUUID != "" {
		readable = p.CanReadResourceSecrets(s.Project, s.Environment, s.UUID) && p.CanManageEnvironment(s.Project, s.Environment, s.UUID)
	}
	if readable {
		item["output"], err = redaction.ActivityOutput(log)
	}
	return item, err
}
