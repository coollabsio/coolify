package apiwrite

import (
	"context"
	"database/sql"

	"app/internal/sqltext"
)

// Each calls scan for each row of a query.
func Each(ctx context.Context, db Querier, query sqltext.SQL, scan func(*sql.Rows) error, args ...any) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Column gives the only column of a query. The list is nil without rows.
func Column[T any](ctx context.Context, db Querier, query sqltext.SQL, args ...any) (list []T, err error) {
	err = Each(ctx, db, query, func(rows *sql.Rows) error {
		var value T
		if err := rows.Scan(&value); err != nil {
			return err
		}
		list = append(list, value)
		return nil
	}, args...)
	if err != nil {
		return nil, err
	}
	return list, nil
}
