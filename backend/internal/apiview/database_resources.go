package apiview

import (
	"cmp"
	"context"
	"slices"

	"app/internal/access"
	"app/internal/sqltext"
)

// DatabaseResources includes all standalone engines in PHP's DATABASE_TYPES order.
func DatabaseResources(ctx context.Context, db *sqltext.DB, p access.Principal) ([]map[string]any, error) {
	rows, err := QueryDatabases(ctx, db, p, DatabaseFilters{})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b DatabaseRecord) int {
		return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.ID, b.ID))
	})
	servers := map[int64]map[string]any{}
	byEngine := make(map[string][]map[string]any)
	for _, r := range rows {
		d, err := r.Payload(ctx, db, p, true, servers)
		if err != nil {
			return nil, err
		}
		d["laravel_through_key"] = r.projectID
		d["type"] = d["database_type"]
		delete(d, "runtime_environment_variables")
		byEngine[r.engine.name] = append(byEngine[r.engine.name], d)
	}
	var out []map[string]any
	for _, eng := range databaseEngines {
		out = append(out, byEngine[eng.name]...)
	}
	return out, nil
}
