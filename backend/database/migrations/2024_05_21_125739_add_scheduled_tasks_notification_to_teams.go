package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addScheduledTasksNotificationToTeams(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("telegram_notifications_scheduled_tasks").Default(true)
		table.Boolean("smtp_notifications_scheduled_tasks").Default(false)
		table.Boolean("discord_notifications_scheduled_tasks").Default(true)
		table.Text("telegram_notifications_scheduled_tasks_thread_id").Nullable()
	})
}
