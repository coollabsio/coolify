package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func dropImageDefaultFromStandaloneSqlitesTable(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_sqlites", func(table *schema.Blueprint) {
		table.String("image").Change()
	})
}
