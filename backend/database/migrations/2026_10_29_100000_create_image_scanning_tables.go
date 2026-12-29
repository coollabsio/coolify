package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createImageScanningTables(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.JSONB("scan_gate_result").Nullable()
		table.BigInteger("scan_gate_bypassed_by").Nullable().References("users").NullOnDelete()
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "image_scan_policies", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("scope_type").Nullable()
		table.ForeignID("scope_id").Nullable()
		table.String("gate_mode").Nullable()
		table.String("on_scan_error").Nullable()
		table.Boolean("count_medium").Nullable()
		table.Timestamps()
		table.Unique("scope_type", "scope_id")
	}); err != nil {
		return err
	}
	if err := exec(ctx, `insert into "image_scan_policies" ("uuid", "scope_type", "scope_id", "gate_mode", "on_scan_error", "count_medium", "created_at", "updated_at") values (substr(md5(gen_random_uuid()::text), 1, 24), null, null, 'off', 'deploy', false, date_trunc('second', now()), date_trunc('second', now()))`); err != nil {
		return err
	}
	if err := schema.Create(ctx, "image_scan_ignores", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.String("resource_type").Nullable()
		table.ForeignID("resource_id").Nullable()
		table.String("vulnerability_id").Length(64).Nullable()
		table.String("package").Length(214).Nullable()
		table.String("reason").Length(500)
		table.Timestamp("expires_at").Nullable()
		table.BigInteger("created_by").Nullable().References("users").NullOnDelete()
		table.Timestamps()
		table.Index("resource_type", "resource_id")
		table.Index("team_id", "resource_type", "resource_id")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "image_sboms", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("server_id").Constrained().CascadeOnDelete()
		table.String("image_id").Length(80)
		table.String("platform").Length(32)
		table.JSONB("packages")
		table.Boolean("packages_truncated").Default(false)
		table.Timestamp("last_used_at")
		table.Unique("server_id", "image_id")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "image_scans", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("server_id").Constrained().CascadeOnDelete()
		table.ForeignID("image_sbom_id").Nullable().Constrained().NullOnDelete()
		table.String("image_id").Length(80)
		table.String("repo_digest").Length(80).Nullable()
		table.String("resource_type")
		table.ForeignID("resource_id")
		table.String("image_ref").Length(512)
		table.ForeignID("deployment_queue_id").Nullable().References("application_deployment_queues").NullOnDelete()
		table.String("status")
		table.String("error_code").Nullable()
		table.JSONB("error_context").Nullable()
		table.JSONB("summary").Nullable()
		table.JSONB("findings").Nullable()
		table.JSONB("candidates").Nullable()
		table.String("base_image_ref").Length(512).Nullable()
		table.Boolean("builds_image").Default(false)
		table.Boolean("is_baseline").Default(true)
		table.Timestamp("grype_db_built_at").Nullable()
		table.Timestamp("scanned_at").Nullable()
		table.Timestamps()
		table.Index("resource_type", "resource_id")
		table.Unique("resource_type", "resource_id", "image_id")
		table.Index("server_id", "image_id")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "image_scan_notification_states", func(table *schema.Blueprint) {
		table.ID()
		table.String("resource_type")
		table.ForeignID("resource_id")
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.JSONB("notified_ids").Nullable()
		table.JSONB("notified_candidates").Nullable()
		table.JSONB("digest_ids").Nullable()
		table.Boolean("is_baseline").Default(true)
		table.Boolean("check_reported").Default(false)
		table.SmallInteger("held_digests").Default(0)
		table.ForeignID("baseline_deployment_queue_id").Nullable()
		table.Timestamps()
		table.Unique("resource_type", "resource_id")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("is_image_scan_enabled").Default(false)
		table.Integer("image_candidate_scans_today").Default(0)
		table.Date("image_candidate_scans_date").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("scan_images_on_new_servers").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_image_scan_enabled").Default(true)
		table.Boolean("image_builds_by_team").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.JSON("docker_compose_image_overrides").Nullable()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "email_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("image_vulnerabilities_email_notifications").Default(true)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "discord_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("image_vulnerabilities_discord_notifications").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "telegram_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("image_vulnerabilities_telegram_notifications").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "slack_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("image_vulnerabilities_slack_notifications").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "pushover_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("image_vulnerabilities_pushover_notifications").Default(false)
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "webhook_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("image_vulnerabilities_webhook_notifications").Default(false)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "telegram_notification_settings", func(table *schema.Blueprint) {
		table.Text("telegram_notifications_image_vulnerabilities_thread_id").Nullable()
	})
}
