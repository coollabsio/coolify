package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitReachedNotificationsToSlackNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "slack_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("restart_limit_reached_slack_notifications").Default(true)
	})
}
