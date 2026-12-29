package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPublicPortTimeoutToDatabases(ctx context.Context) error {
	if err := addMissing(ctx, "standalone_postgresqls", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mysqls", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mariadbs", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_redis", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mongodbs", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_clickhouses", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_keydbs", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_dragonflies", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	}); err != nil {
		return err
	}
	return addMissing(ctx, "service_databases", "public_port_timeout", func(table *schema.Blueprint) {
		table.Integer("public_port_timeout").Nullable().Default(3600)
	})
}
