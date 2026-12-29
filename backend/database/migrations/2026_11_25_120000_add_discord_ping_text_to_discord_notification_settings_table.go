package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDiscordPingTextToDiscordNotificationSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "discord_notification_settings", func(table *schema.Blueprint) {
		table.String("discord_ping_text").Length(500).Nullable()
	})
}
