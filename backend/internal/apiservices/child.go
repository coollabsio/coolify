package apiservices

import (
	"context"
	"database/sql"

	"app/internal/access"
)

// Child is removeSensitiveData() of an application or a database of a service,
// for the reply of an update. The caller checked the access.
func Child(ctx context.Context, db *sql.DB, team, service int64, uuid string, app bool) (map[string]any, error) {
	items, err := loadChildren(ctx, db, team, []int64{service}, app)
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

// Status is $service->status, and whether a start is in progress.
func Status(ctx context.Context, db *sql.DB, p access.Principal, uuid string) (string, bool, error) {
	services, err := list(ctx, db, p, uuid, filters{})
	if err != nil {
		return "", false, err
	}
	if len(services) == 0 {
		return "", false, sql.ErrNoRows
	}
	id, starting := services[0].id, services[0].starting
	applications, err := loadChildren(ctx, db, p.TeamID, []int64{id}, true)
	if err != nil {
		return "", false, err
	}
	databases, err := loadChildren(ctx, db, p.TeamID, []int64{id}, false)
	return status(starting, applications[id], databases[id]), starting, err
}
