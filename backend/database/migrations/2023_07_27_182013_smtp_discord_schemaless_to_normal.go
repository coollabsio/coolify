package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func smtpDiscordSchemalessToNormal(ctx context.Context) error {
	if err := schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("smtp_enabled").Default(false)
		table.String("smtp_from_address").Nullable()
		table.String("smtp_from_name").Nullable()
		table.String("smtp_recipients").Nullable()
		table.String("smtp_host").Nullable()
		table.Integer("smtp_port").Nullable()
		table.String("smtp_encryption").Nullable()
		table.Text("smtp_username").Nullable()
		table.Text("smtp_password").Nullable()
		table.Integer("smtp_timeout").Nullable()
		table.Boolean("smtp_notifications_test").Default(true)
		table.Boolean("smtp_notifications_deployments").Default(false)
		table.Boolean("smtp_notifications_status_changes").Default(false)
		table.Boolean("discord_enabled").Default(false)
		table.String("discord_webhook_url").Nullable()
		table.Boolean("discord_notifications_test").Default(true)
		table.Boolean("discord_notifications_deployments").Default(true)
		table.Boolean("discord_notifications_status_changes").Default(true)
	}); err != nil {
		return err
	}
	// The PHP file no longer reads these JSON columns: with the models of today, it resets the settings to their defaults.
	if err := exec(ctx, `
update "teams" set
    "smtp_enabled" = coalesce((smtp->>'enabled')::boolean, false),
    "smtp_from_address" = smtp->>'from_address',
    "smtp_from_name" = smtp->>'from_name',
    "smtp_recipients" = smtp->>'recipients',
    "smtp_host" = smtp->>'host',
    "smtp_port" = (smtp->>'port')::integer,
    "smtp_encryption" = smtp->>'encryption',
    "smtp_username" = smtp->>'username',
    "smtp_password" = smtp->>'password',
    "smtp_timeout" = (smtp->>'timeout')::integer,
    "smtp_notifications_test" = coalesce((smtp_notifications->>'test')::boolean, true),
    "smtp_notifications_deployments" = coalesce((smtp_notifications->>'deployments')::boolean, false),
    "smtp_notifications_status_changes" = coalesce((smtp_notifications->>'status_changes')::boolean, false),
    "discord_enabled" = coalesce((discord->>'enabled')::boolean, false),
    "discord_webhook_url" = discord->>'webhook_url',
    "discord_notifications_test" = coalesce((discord_notifications->>'test')::boolean, true),
    "discord_notifications_deployments" = coalesce((discord_notifications->>'deployments')::boolean, true),
    "discord_notifications_status_changes" = coalesce((discord_notifications->>'status_changes')::boolean, true)
`); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.DropColumn("smtp", "smtp_notifications", "discord", "discord_notifications")
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("smtp_enabled").Default(false)
		table.String("smtp_from_address").Nullable()
		table.String("smtp_from_name").Nullable()
		table.Text("smtp_recipients").Nullable()
		table.String("smtp_host").Nullable()
		table.Integer("smtp_port").Nullable()
		table.String("smtp_encryption").Nullable()
		table.Text("smtp_username").Nullable()
		table.Text("smtp_password").Nullable()
		table.Integer("smtp_timeout").Nullable()
	}); err != nil {
		return err
	}
	if err := exec(ctx, `
update "instance_settings" set
    "smtp_enabled" = coalesce((smtp->>'enabled')::boolean, false),
    "smtp_from_address" = smtp->>'from_address',
    "smtp_from_name" = smtp->>'from_name',
    "smtp_recipients" = smtp->>'recipients',
    "smtp_host" = smtp->>'host',
    "smtp_port" = (smtp->>'port')::integer,
    "smtp_encryption" = smtp->>'encryption',
    "smtp_username" = smtp->>'username',
    "smtp_password" = smtp->>'password',
    "smtp_timeout" = (smtp->>'timeout')::integer
`); err != nil {
		return err
	}
	r := newRun(ctx)
	if err := encryptColumns("teams", "smtp_password")(r); err != nil {
		return err
	}
	if err := encryptColumns("instance_settings", "smtp_password")(r); err != nil {
		return err
	}
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.DropColumn("smtp")
	})
}
