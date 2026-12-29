package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIncludeCoolifyDefaultVariablesToResources(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_keydbs", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_dragonflies", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "standalone_sqlites", func(table *schema.Blueprint) {
		table.Boolean("include_coolify_default_variables").Default(true)
	})
}
