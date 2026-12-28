package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRestartLimitReachedNotificationsToDiscordNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "discord_notification_settings", func(table *schema.Blueprint) {
		table.Boolean("restart_limit_reached_discord_notifications").Default(true)
	})
}
