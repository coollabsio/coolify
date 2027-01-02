package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addWatchPathsToApps(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("watch_paths").Nullable()
	})
}
