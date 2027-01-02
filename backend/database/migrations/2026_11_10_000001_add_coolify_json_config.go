package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCoolifyJsonConfig(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_keydbs", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_dragonflies", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_sqlites", func(table *schema.Blueprint) {
		table.String("config_key").Length(63).Nullable()
		table.Unique("environment_id", "config_key")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.JSON("config_meta").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.JSON("config_meta").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("has_unlinked_config_file").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "environment_config_links", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("environment_id").Constrained().CascadeOnDelete()
		table.String("mode").Length(16)
		table.String("source_type").Nullable()
		table.ForeignID("source_id").Nullable()
		table.ForeignID("private_key_id").Nullable().Constrained().NullOnDelete()
		table.String("repository").Nullable()
		table.String("branch").Nullable()
		table.String("file_path").Default("coolify.json")
		table.ForeignID("read_server_id").Nullable().References("servers").NullOnDelete()
		table.String("destination_type").Nullable()
		table.ForeignID("destination_id").Nullable()
		table.Text("webhook_secret").Nullable()
		table.Boolean("auto_apply").Default(true)
		table.Timestamp("suspended_at").Nullable()
		table.BigInteger("suspended_by").Nullable().References("users").NullOnDelete()
		table.BigInteger("created_by").Nullable().References("users").NullOnDelete()
		table.String("pending_commit_sha").Nullable()
		table.JSON("pending_held_deployments").Nullable()
		table.Timestamp("pending_pushed_at").Nullable()
		table.ForeignID("last_applied_revision_id").Nullable()
		table.Timestamps()
		table.Index("source_type", "source_id")
		table.Index("destination_type", "destination_id")
		table.Unique("environment_id")
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "environment_config_revisions", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("link_id").References("environment_config_links").CascadeOnDelete()
		table.String("trigger").Length(16)
		table.String("commit_sha").Nullable()
		table.String("file_hash").Length(64).Nullable()
		table.Text("file_contents").Nullable()
		table.BigInteger("created_by").Nullable().References("users").NullOnDelete()
		table.String("state_hash").Length(64).Nullable()
		table.SmallInteger("format_version").Nullable()
		table.JSON("plan").Nullable()
		table.String("status").Length(24).Index()
		table.Text("error").Nullable()
		table.BigInteger("approved_by").Nullable().References("users").NullOnDelete()
		table.Timestamp("approved_at").Nullable()
		table.JSON("delete_data").Nullable()
		table.JSON("held_deployments").Nullable()
		table.Timestamp("started_at").Nullable()
		table.Timestamp("applied_at").Nullable()
		table.Timestamps()
	})
}
