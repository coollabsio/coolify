package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRedactAllEnvValuesInLogsToResources(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	})
}
