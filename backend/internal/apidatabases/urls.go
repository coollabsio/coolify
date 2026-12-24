package apidatabases

import (
	"context"
	"database/sql"
	"errors"

	"app/internal/access"
)

// URLs are the connection strings of a database. External is nil without a
// public port.
type URLs struct{ Internal, External any }

// ConnectionURLs returns nil when the caller cannot read the secrets of the database.
func ConnectionURLs(ctx context.Context, db *sql.DB, p access.Principal, uuid string) (*URLs, error) {
	records, err := query(ctx, db, p, filters{uuid: uuid})
	if err != nil {
		return nil, err
	}
	if len(records) != 1 {
		return nil, errors.New("the database is gone")
	}
	if !records[0].sensitive {
		return nil, nil
	}
	data, err := records[0].payload(ctx, db, p, false, map[int64]map[string]any{})
	if err != nil {
		return nil, err
	}
	return &URLs{data["internal_db_url"], data["external_db_url"]}, nil
}
