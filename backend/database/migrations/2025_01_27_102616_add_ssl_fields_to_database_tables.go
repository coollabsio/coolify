package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSslFieldsToDatabaseTables(ctx context.Context) error {
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(false)
		table.Enum("ssl_mode", "allow", "prefer", "require", "verify-ca", "verify-full").Default("require")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(false)
		table.Enum("ssl_mode", "PREFERRED", "REQUIRED", "VERIFY_CA", "VERIFY_IDENTITY").Default("REQUIRED")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_keydbs", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_dragonflies", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(false)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(true)
		table.Enum("ssl_mode", "allow", "prefer", "require", "verify-full").Default("require")
	})
}
