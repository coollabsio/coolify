package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNixpkgsarchiveToApplications(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("nixpkgsarchive").Nullable()
	})
}
