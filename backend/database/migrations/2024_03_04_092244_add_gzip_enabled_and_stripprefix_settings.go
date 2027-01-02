package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addGzipEnabledAndStripprefixSettings(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_gzip_enabled").Default(true)
		table.Boolean("is_stripprefix_enabled").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_stripprefix_enabled").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.Boolean("is_gzip_enabled").Default(true)
		table.Boolean("is_stripprefix_enabled").Default(true)
	})
}
