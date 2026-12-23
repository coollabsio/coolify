package apiservices

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"app/internal/access"
)

// Resources uses the nested resource projection across all visible environments.
func Resources(ctx context.Context, db *sql.DB, p access.Principal) ([]map[string]any, error) {
	rows, err := list(ctx, db, p, "", filters{})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b service) int {
		return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.id, b.id))
	})
	for _, r := range rows {
		r.data["laravel_through_key"] = r.projectID
	}
	out, _, err := hydrate(ctx, db, p, rows, filters{}, true)
	return out, err
}
