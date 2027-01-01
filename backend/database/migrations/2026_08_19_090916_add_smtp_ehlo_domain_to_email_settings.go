package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSmtpEhloDomainToEmailSettings(ctx context.Context) error {
	if err := schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("smtp_ehlo_domain").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "email_notification_settings", func(table *schema.Blueprint) {
		table.String("smtp_ehlo_domain").Nullable()
	})
}
