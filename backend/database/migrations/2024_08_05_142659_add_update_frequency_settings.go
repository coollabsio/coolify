package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUpdateFrequencySettings(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("auto_update_frequency").Default("0 0 * * *")
		table.String("update_check_frequency").Default("0 * * * *")
		table.Boolean("new_version_available").Default(false)
	})
}
