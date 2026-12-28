package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartTrackingToStandaloneDatabases(ctx context.Context) error {
	if err := addMissing(ctx, "standalone_postgresqls", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_postgresqls", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_postgresqls", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mysqls", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mysqls", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mysqls", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mariadbs", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mariadbs", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mariadbs", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_redis", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_redis", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_redis", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mongodbs", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mongodbs", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_mongodbs", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_keydbs", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_keydbs", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_keydbs", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_dragonflies", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_dragonflies", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_dragonflies", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_clickhouses", "restart_count", func(table *schema.Blueprint) {
		table.Integer("restart_count").Default(0)
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "standalone_clickhouses", "last_restart_at", func(table *schema.Blueprint) {
		table.Timestamp("last_restart_at").Nullable()
	}); err != nil {
		return err
	}
	return addMissing(ctx, "standalone_clickhouses", "last_restart_type", func(table *schema.Blueprint) {
		table.String("last_restart_type").Length(10).Nullable()
	})
}
