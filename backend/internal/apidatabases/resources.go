package apidatabases

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"app/internal/access"
)

// Resources includes all standalone engines in PHP's DATABASE_TYPES order.
func Resources(ctx context.Context, db *sql.DB, p access.Principal) ([]map[string]any, error) {
	rows, err := query(ctx, db, p, filters{})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b record) int {
		return cmp.Or(cmp.Compare(a.projectID, b.projectID), cmp.Compare(a.id, b.id))
	})
	servers := map[int64]map[string]any{}
	byEngine := make(map[string][]map[string]any)
	for _, r := range rows {
		d, err := r.payload(ctx, db, p, true, servers)
		if err != nil {
			return nil, err
		}
		d["laravel_through_key"] = r.projectID
		d["type"] = d["database_type"]
		delete(d, "runtime_environment_variables")
		byEngine[r.engine.name] = append(byEngine[r.engine.name], d)
	}
	var out []map[string]any
	for _, eng := range engines {
		out = append(out, byEngine[eng.name]...)
	}
	return out, nil
}
