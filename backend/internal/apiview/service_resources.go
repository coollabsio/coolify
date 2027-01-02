package apiview

import (
	"cmp"
	"context"
	"slices"

	"app/internal/access"
	"app/internal/sqltext"
)

// ServiceResources uses the nested resource projection across all visible environments.
func ServiceResources(ctx context.Context, db *sqltext.DB, p access.Principal) ([]map[string]any, error) {
	rows, err := ListServices(ctx, db, p, "", ServiceFilters{})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b ServiceRecord) int {
		return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.ID, b.ID))
	})
	for _, r := range rows {
		r.data["laravel_through_key"] = r.projectID
	}
	out, _, err := HydrateServices(ctx, db, p, rows, ServiceFilters{}, true)
	return out, err
}
