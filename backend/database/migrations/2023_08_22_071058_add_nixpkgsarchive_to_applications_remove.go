package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNixpkgsarchiveToApplicationsRemove(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.DropColumn("nixpkgsarchive")
	})
}
