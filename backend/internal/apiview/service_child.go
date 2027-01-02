package apiview

import (
	"context"
	"database/sql"

	"app/internal/sqltext"
)

// ServiceChild is removeSensitiveData() of an application or a database of a service,
// for the reply of an update. The caller checked the access.
func ServiceChild(ctx context.Context, db *sqltext.DB, team, service int64, uuid string, app bool) (map[string]any, error) {
	items, err := LoadServiceChildren(ctx, db, team, []int64{service}, app)
	if err != nil {
		return nil, err
	}
	for _, item := range items[service] {
		if item["uuid"] == uuid {
			delete(item, "id")
			if !app {
				delete(item, "service_id")
			}
			return item, nil
		}
	}
	return nil, sql.ErrNoRows
}
