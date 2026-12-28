package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsContainerLabelsReadonly(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_container_label_readonly_enabled").Default(false)
	})
}
