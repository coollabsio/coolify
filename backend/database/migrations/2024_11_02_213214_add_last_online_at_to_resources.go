package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLastOnlineAtToResources(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "service_databases", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_keydbs", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_dragonflies", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.Timestamp("last_online_at").Default(now())
	})
}
