package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addContainerEscapeToggle(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_container_label_escape_enabled").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.Boolean("is_container_label_escape_enabled").Default(true)
	})
}
