package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeRestartLimitsFromDatabases(ctx context.Context) error {
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_keydbs", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_dragonflies", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.DropColumn("max_restart_count", "restart_limit_reached")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.DropColumn("restart_count", "max_restart_count", "restart_limit_reached", "last_restart_at", "last_restart_type")
	})
}
