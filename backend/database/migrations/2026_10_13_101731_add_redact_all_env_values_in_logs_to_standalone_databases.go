package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRedactAllEnvValuesInLogsToStandaloneDatabases(ctx context.Context) error {
	if err := addMissing(ctx, "standalone_postgresqls", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_redis", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mongodbs", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mysqls", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mariadbs", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_keydbs", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_dragonflies", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_clickhouses", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	}); err != nil {
		return err
	}
	return addMissing(ctx, "standalone_sqlites", "redact_all_env_values_in_logs", func(table *schema.Blueprint) {
		table.Boolean("redact_all_env_values_in_logs").Default(true)
	})
}
