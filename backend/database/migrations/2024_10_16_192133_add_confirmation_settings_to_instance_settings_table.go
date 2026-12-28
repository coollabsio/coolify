package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addConfirmationSettingsToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("disable_two_step_confirmation").Default(false)
	})
}
