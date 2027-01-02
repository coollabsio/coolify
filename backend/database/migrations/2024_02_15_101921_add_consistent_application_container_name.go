package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addConsistentApplicationContainerName(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_consistent_container_name_enabled").Default(false)
	})
}
