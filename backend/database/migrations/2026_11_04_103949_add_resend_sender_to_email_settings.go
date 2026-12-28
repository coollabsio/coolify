package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addResendSenderToEmailSettings(ctx context.Context) error {
	if has, err := schema.HasColumn(ctx, "instance_settings", "resend_from_address"); err != nil {
		return err
	} else if !has {
		if err := addMissing(ctx, "instance_settings", "resend_from_address", func(table *schema.Blueprint) {
			table.Text("resend_from_address").Nullable()
		}); err != nil {
			return err
		}
		if err := addMissing(ctx, "instance_settings", "resend_from_name", func(table *schema.Blueprint) {
			table.Text("resend_from_name").Nullable()
		}); err != nil {
			return err
		}
		if err := exec(ctx, `update "instance_settings" set "resend_from_address" = smtp_from_address, "resend_from_name" = smtp_from_name`); err != nil {
			return err
		}
	}
	if has, err := schema.HasColumn(ctx, "email_notification_settings", "resend_from_address"); err != nil {
		return err
	} else if !has {
		if err := addMissing(ctx, "email_notification_settings", "resend_from_address", func(table *schema.Blueprint) {
			table.Text("resend_from_address").Nullable()
		}); err != nil {
			return err
		}
		if err := addMissing(ctx, "email_notification_settings", "resend_from_name", func(table *schema.Blueprint) {
			table.Text("resend_from_name").Nullable()
		}); err != nil {
			return err
		}
		if err := exec(ctx, `update "email_notification_settings" set "resend_from_address" = smtp_from_address, "resend_from_name" = smtp_from_name`); err != nil {
			return err
		}
	}
	return nil
}
