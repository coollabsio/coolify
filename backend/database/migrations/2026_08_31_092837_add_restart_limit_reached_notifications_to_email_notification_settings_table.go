package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitReachedNotificationsToEmailNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "email_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("restart_limit_reached_email_notifications").Default(true)
	})
}
