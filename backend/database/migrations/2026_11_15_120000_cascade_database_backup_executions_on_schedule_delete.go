package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func cascadeDatabaseBackupExecutionsOnScheduleDelete(ctx context.Context) error {
	if err := exec(ctx, `delete from "scheduled_database_backup_executions" where not exists (select 1 from "scheduled_database_backups" where "scheduled_database_backups"."id" = "scheduled_database_backup_executions"."scheduled_database_backup_id")`); err != nil {
		return err
	}
	return schema.Alter(ctx, "scheduled_database_backup_executions", func(table *schema.Blueprint) {
		table.Foreign("scheduled_database_backup_id").References("scheduled_database_backups").Name("db_backup_executions_backup_fk").CascadeOnDelete()
	})
}
