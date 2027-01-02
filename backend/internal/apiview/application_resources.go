package apiview

import (
	"context"
	"database/sql"
	"net/url"

	"app/internal/access"
	"app/internal/sqltext"
)

// ApplicationResources uses the nested resource projection across all visible environments.
func ApplicationResources(ctx context.Context, db *sqltext.DB, p access.Principal) ([]map[string]any, error) {
	q := ApplicationReader{DB: db, Principal: p, Servers: make(map[int64]map[string]any)}
	result, err := q.Fetch(ctx, "environment", "", url.Values{}, nil)
	if err != nil {
		return nil, err
	}
	return result.([]map[string]any), nil
}

// ApplicationList mirrors the resource projection used inside environment details.
func ApplicationList(ctx context.Context, db *sqltext.DB, p access.Principal, environmentUUID string) ([]map[string]any, error) {
	if environmentUUID == "" {
		return nil, sql.ErrNoRows
	}
	q := ApplicationReader{DB: db, Principal: p, Servers: make(map[int64]map[string]any)}
	result, err := q.Fetch(ctx, "environment", "", url.Values{"environment_uuid": {environmentUUID}}, nil)
	if err != nil {
		return nil, err
	}
	return result.([]map[string]any), nil
}
