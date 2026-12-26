package apiview

import (
	"context"
	"database/sql"

	"app/internal/access"
)

// ServiceChild is removeSensitiveData() of an application or a database of a service,
// for the reply of an update. The caller checked the access.
func ServiceChild(ctx context.Context, db *sql.DB, team, service int64, uuid string, app bool) (map[string]any, error) {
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

// ServiceStatus is $service->status. starting is $service->isStarting().
func ServiceStatus(ctx context.Context, db *sql.DB, p access.Principal, uuid string, starting bool) (string, error) {
	services, err := ListServices(ctx, db, p, uuid, ServiceFilters{})
	if err != nil {
		return "", err
	}
	if len(services) == 0 {
		return "", sql.ErrNoRows
	}
	id := services[0].ID
	applications, err := LoadServiceChildren(ctx, db, p.TeamID, []int64{id}, true)
	if err != nil {
		return "", err
	}
	databases, err := LoadServiceChildren(ctx, db, p.TeamID, []int64{id}, false)
	return combinedServiceStatus(starting, applications[id], databases[id]), err
}
