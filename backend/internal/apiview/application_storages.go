package apiview

import (
	"app/internal/cryptreader"
	"app/internal/sqltext"
	"context"
	"encoding/json"
	"strings"
	"time"

	"go.laravel.com/crypt"
)

// The caller must authorize the parent resource before requesting its volumes.
func ApplicationStorages(ctx context.Context, db *sqltext.DB, morph string, id int64, sensitive bool) (map[string]any, error) {
	out := map[string]any{}
	for _, q := range []struct {
		name  string
		query sqltext.SQL
	}{
		{"persistent_storages", `SELECT row_to_json(v) FROM (SELECT id, name, mount_path, host_path, container_id, resource_type, resource_id, created_at, updated_at, is_preview_suffix_enabled, uuid, standalone_sqlite_id, ignores_compose_driver_options, is_external FROM local_persistent_volumes WHERE resource_type=$1 AND resource_id=$2 ORDER BY id) v`},
		{"file_storages", `SELECT row_to_json(v) FROM (SELECT id, uuid, fs_path, mount_path, content, resource_type, resource_id, created_at, updated_at, is_directory, is_host_file, chown, chmod, is_based_on_git, is_preview_suffix_enabled, fs_path_hash, pending_initialization, variable_fs_path, compose_status FROM local_file_volumes WHERE resource_type=$1 AND resource_id=$2 ORDER BY id) v`},
	} {
		rows, err := db.QueryContext(ctx, q.query, morph, id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				return nil, err
			}
			data, err := decodeApplicationRow(raw)
			if err != nil {
				return nil, err
			}
			if q.name == "file_storages" {
				// Only return content to callers with access to the parent resource's secrets.
				if err := decryptApplicationFields(data, "content"); err != nil {
					return nil, err
				}
				data["is_binary"] = data["content"] == "[binary file]"
				data["is_too_large"] = data["content"] == "[file too large to display]"
				data["is_detached_from_compose"] = data["compose_status"] == "detached"
				if !sensitive {
					delete(data, "content")
				}
			}
			items = append(items, data)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		out[q.name] = items
	}
	return out, nil
}

// Match Eloquent's UTC date serialization, preserving all integer IDs.
func decodeApplicationRow(raw string) (map[string]any, error) {
	var item map[string]any
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&item); err != nil {
		return nil, err
	}
	for _, key := range []string{"created_at", "updated_at", "last_restart_at"} {
		if value, ok := item[key].(string); ok {
			if t, err := time.Parse("2006-01-02T15:04:05", value); err == nil {
				item[key] = t.Format("2006-01-02T15:04:05.000000Z")
			}
		}
	}
	return item, nil
}

func decryptApplicationFields(data map[string]any, keys ...string) error {
	var reader *crypt.Encrypter
	for _, key := range keys {
		payload, ok := data[key].(string)
		if !ok {
			continue
		}
		if reader == nil {
			var err error
			reader, err = cryptreader.New()
			if err != nil {
				return err
			}
		}
		plain, err := reader.DecryptString(payload)
		if err != nil {
			return err
		}
		data[key] = plain
	}
	return nil
}
