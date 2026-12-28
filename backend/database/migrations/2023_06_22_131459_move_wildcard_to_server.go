package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func moveWildcardToServer(ctx context.Context) error {
	if err := schema.Alter(ctx, "project_settings", func(table *schema.Blueprint) {
		table.DropColumn("wildcard_domain")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("wildcard_domain").Nullable()
	})
}
