package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNodesToSharedTables(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_file_secret").Default(false)
		table.Integer("secret_file_uid").Nullable()
		table.Integer("secret_file_gid").Nullable()
		table.String("secret_file_mode").Length(4).Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.UUID("instance_uuid").Nullable().Unique()
		table.Boolean("is_nodes_enabled").Default(false)
		table.String("flux_host").Nullable()
		table.Integer("flux_port").Nullable()
		table.String("flux_signing_key_id").Nullable()
		table.Text("flux_signing_public_key").Nullable()
		table.Text("flux_signing_private_key").Nullable()
		table.Text("flux_internal_token").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.String("sha256").Length(64).Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "scheduled_tasks", func(table *schema.Blueprint) {
		table.ForeignID("node_workload_id").Nullable().Constrained().CascadeOnDelete()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "scheduled_volume_backup_executions", func(table *schema.Blueprint) {
		table.String("sha256").Length(64).Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "ssl_certificates", func(table *schema.Blueprint) {
		table.ForeignID("node_cluster_id").Nullable().Constrained().CascadeOnDelete()
		table.ForeignID("server_id").Nullable().Change()
		table.Check("ssl_certificates_one_owner", "(server_id IS NULL) <> (node_cluster_id IS NULL)")
	})
}
