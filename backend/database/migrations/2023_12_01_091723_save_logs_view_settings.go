package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func saveLogsViewSettings(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_include_timestamps").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_include_timestamps").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.Boolean("is_include_timestamps").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.Boolean("is_include_timestamps").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Boolean("is_include_timestamps").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.Boolean("is_include_timestamps").Default(false)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.Boolean("is_include_timestamps").Default(false)
	})
}
