package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDrainLogEnableByService(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.Boolean("is_log_drain_enabled").Default(false)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Boolean("log_drain_notification_sent").Default(false)
	})
}
