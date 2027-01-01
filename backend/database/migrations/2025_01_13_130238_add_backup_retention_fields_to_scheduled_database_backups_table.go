package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBackupRetentionFieldsToScheduledDatabaseBackupsTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.RenameColumn("number_of_backups_locally", "database_backup_retention_amount_locally")
		table.Integer("database_backup_retention_amount_locally").Default(0).Change()
		table.Integer("database_backup_retention_days_locally").Default(0)
		table.Decimal("database_backup_retention_max_storage_locally", 17, 7).Default("0")
		table.Integer("database_backup_retention_amount_s3").Default(0)
		table.Integer("database_backup_retention_days_s3").Default(0)
		table.Decimal("database_backup_retention_max_storage_s3", 17, 7).Default("0")
	})
}
