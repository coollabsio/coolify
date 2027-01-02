package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func switchUpReadonlyLabels(ctx context.Context) error {
	if err := exec(ctx, `update "application_settings" set "is_container_label_readonly_enabled" = NOT is_container_label_readonly_enabled`); err != nil {
		return err
	}
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_container_label_readonly_enabled").Default(true).Change()
	})
}
