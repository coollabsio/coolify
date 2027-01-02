package apiview

import (
	"context"
	"errors"

	"app/internal/access"
	"app/internal/sqltext"
)

// DatabaseURLs are the connection strings of a database. External is nil without a
// public port.
type DatabaseURLs struct{ Internal, External any }

// DatabaseConnectionURLs returns nil when the caller cannot read the secrets of the database.
func DatabaseConnectionURLs(ctx context.Context, db *sqltext.DB, p access.Principal, uuid string) (*DatabaseURLs, error) {
	records, err := QueryDatabases(ctx, db, p, DatabaseFilters{UUID: uuid})
	if err != nil {
		return nil, err
	}
	if len(records) != 1 {
		return nil, errors.New("the database is gone")
	}
	if !records[0].Sensitive {
		return nil, nil
	}
	data, err := records[0].Payload(ctx, db, p, false, map[int64]map[string]any{})
	if err != nil {
		return nil, err
	}
	return &DatabaseURLs{data["internal_db_url"], data["external_db_url"]}, nil
}
