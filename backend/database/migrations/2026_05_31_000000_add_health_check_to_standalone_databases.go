package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHealthCheckToStandaloneDatabases(ctx context.Context) error {
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_dragonflies", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_keydbs", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
	})
}
