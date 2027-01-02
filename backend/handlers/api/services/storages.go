package services

import (
	"context"
	"database/sql"

	"app/internal/access"
	"app/internal/apiview"
	"app/internal/cryptreader"
	"app/internal/sqltext"
	"go.laravel.com/crypt"
)

const volumesSQL = `WITH owners AS (
 SELECT id,uuid,service_id,'App\Models\ServiceApplication' AS model,'application' AS kind FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL
 UNION ALL
 SELECT id,uuid,service_id,'App\Models\ServiceDatabase','database' FROM service_databases WHERE service_id=$1 AND application_id IS NULL AND deleted_at IS NULL
)
SELECT row_to_json(item) FROM owners o
JOIN services s ON s.id=o.service_id
JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id
JOIN `
const volumeFields = ` c ON c.resource_type=o.model AND c.resource_id=o.id
CROSS JOIN LATERAL (SELECT c.id,c.uuid,c.mount_path,c.resource_id,o.uuid AS resource_uuid,o.kind AS resource_type,
 c.is_preview_suffix_enabled,` + apiview.ServiceDates + `,`
const volumesEnd = `) item WHERE p.team_id=$2 AND s.deleted_at IS NULL ORDER BY c.id`

func storages(ctx context.Context, db *sqltext.DB, p access.Principal, s apiview.ServiceRecord) (apiview.ServiceItem, error) {
	result := apiview.ServiceItem{}
	for _, files := range []bool{false, true} {
		table, key, fields := sqltext.SQL("local_persistent_volumes"), "persistent_storages", sqltext.SQL("c.name,c.host_path,c.container_id,c.standalone_sqlite_id,c.ignores_compose_driver_options,c.is_external")
		if files {
			table, key = "local_file_volumes", "file_storages"
			fields = "c.fs_path,c.content,c.is_directory,c.is_host_file,c.chown,c.chmod,c.is_based_on_git,c.fs_path_hash,c.pending_initialization,c.variable_fs_path,c.compose_status"
		}
		rows, err := db.QueryContext(ctx, volumesSQL+table+volumeFields+fields+volumesEnd, s.ID, p.TeamID)
		if err != nil {
			return nil, err
		}
		items, err := volumes(rows, files, p.Sensitive)
		if err != nil {
			return nil, err
		}
		result[key] = items
	}
	return result, nil
}

// volumes shows the content of a file only to a token that reads all secrets of the team. The policies of the parts of a
// service have no rule for secrets, so a grant for the service is not enough.
func volumes(rows *sql.Rows, files, sensitive bool) ([]apiview.ServiceItem, error) {
	defer rows.Close()
	out := []apiview.ServiceItem{}
	var reader *crypt.Encrypter
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		item, err := apiview.DecodeServiceItem(raw)
		if err != nil {
			return nil, err
		}
		if files {
			content, _ := item["content"].(string)
			if content != "" {
				if reader == nil {
					reader, err = cryptreader.New()
					if err != nil {
						return nil, err
					}
				}
				content, err = cryptreader.String(reader, content)
				if err != nil {
					return nil, err
				}
				item["content"] = content
			}
			if !sensitive {
				delete(item, "content")
			}
			item["is_binary"] = content == "[binary file]"
			item["is_too_large"] = content == "[file too large to display]"
			item["is_detached_from_compose"] = item["compose_status"] == "detached"
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
