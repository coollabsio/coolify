package apiapps

import (
	"context"
	"database/sql"
	"net/url"

	"app/internal/access"
)

// Resources uses the nested resource projection across all visible environments.
func Resources(ctx context.Context, db *sql.DB, p access.Principal) ([]map[string]any, error) {
	q := reader{db: db, p: p, servers: make(map[int64]map[string]any)}
	result, err := q.read(ctx, "environment", "", url.Values{}, nil)
	if err != nil {
		return nil, err
	}
	return result.([]map[string]any), nil
}
