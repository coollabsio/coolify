package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createNotificationThrottlesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "notification_throttles", func(table *schema.Blueprint) {
		table.ID()
		table.String("notifiable_type")
		table.ForeignID("notifiable_id")
		table.String("notification")
		table.TimestampTZ("sent_at")
		table.Index("notifiable_type", "notifiable_id")
		table.Unique("notifiable_type", "notifiable_id", "notification")
	}); err != nil {
		return err
	}
	if err := exec(ctx, `
insert into "notification_throttles" ("notifiable_type", "notifiable_id", "notification", "sent_at")
    select 'App\Models\Server', "id", 'App\Notifications\Server\Unreachable', coalesce("updated_at", date_trunc('second', now())) from "servers"
    where "unreachable_notification_sent" = true order by "id"
`); err != nil {
		return err
	}
	if err := exec(ctx, `
insert into "notification_throttles" ("notifiable_type", "notifiable_id", "notification", "sent_at")
    select 'App\Models\ScheduledDatabaseBackup', "id", 'App\Notifications\Database\BackupMissing', "missing_backup_notification_sent_at"
    from "scheduled_database_backups" where "missing_backup_notification_sent_at" is not null order by "id"
`); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.DropColumn("unreachable_notification_sent")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.DropColumn("missing_backup_notification_sent_at")
	})
}
