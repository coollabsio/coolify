package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createProjectSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "project_settings", func(table *schema.Blueprint) {
		table.ID()
		table.String("wildcard_domain").Nullable()
		table.ForeignID("project_id")
		table.Timestamps()
	})
}
