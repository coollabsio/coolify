package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBackupNotificationsToTeams(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("smtp_notifications_database_backups").Default(true)
		table.Boolean("discord_notifications_database_backups").Default(true)
	})
}
