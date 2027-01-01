package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDiscordNotificationsToTeams(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("telegram_enabled").Default(false)
		table.Text("telegram_token").Nullable()
		table.Text("telegram_chat_id").Nullable()
		table.Boolean("telegram_notifications_test").Default(true)
		table.Boolean("telegram_notifications_deployments").Default(true)
		table.Boolean("telegram_notifications_status_changes").Default(true)
		table.Boolean("telegram_notifications_database_backups").Default(true)
	})
}
