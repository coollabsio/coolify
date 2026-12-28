package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerValidationLimitsToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Integer("server_validation_rate_limit_seconds").Default(600)
		table.Integer("server_validation_max_failures_per_ip").Default(10)
		table.Integer("server_validation_max_failures_per_team").Default(30)
	})
}
