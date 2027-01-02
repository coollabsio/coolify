package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNamedSmtpServersToEmailSettings(ctx context.Context) error {
	if err := addMissing(ctx, "instance_settings", "smtp_server_name", func(table *schema.Blueprint) {
		table.String("smtp_server_name").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "instance_settings", "smtp_servers", func(table *schema.Blueprint) {
		table.Text("smtp_servers").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "email_notification_settings", "smtp_server_name", func(table *schema.Blueprint) {
		table.String("smtp_server_name").Nullable()
	}); err != nil {
		return err
	}
	return addMissing(ctx, "email_notification_settings", "smtp_servers", func(table *schema.Blueprint) {
		table.Text("smtp_servers").Nullable()
	})
}
