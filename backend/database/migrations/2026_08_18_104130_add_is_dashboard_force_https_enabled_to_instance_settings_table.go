package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsDashboardForceHttpsEnabledToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_dashboard_force_https_enabled").Default(true)
	})
}
