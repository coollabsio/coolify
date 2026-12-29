package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createScheduledVolumeBackupsTable(ctx context.Context) error {
	return schema.Create(ctx, "scheduled_volume_backups", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("backupable_type")
		table.ForeignID("backupable_id")
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.ForeignID("s3_storage_id").Nullable().Constrained().NullOnDelete()
		table.String("frequency")
		table.Boolean("enabled").Default(true)
		table.Boolean("save_s3").Default(false)
		table.Boolean("disable_local_backup").Default(false)
		table.Boolean("stop_during_backup").Default(false)
		table.Integer("retention_amount_locally").Default(7)
		table.Integer("retention_days_locally").Default(0)
		table.Decimal("retention_max_storage_locally", 17, 7).Default("0")
		table.Integer("retention_amount_s3").Default(7)
		table.Integer("retention_days_s3").Default(0)
		table.Decimal("retention_max_storage_s3", 17, 7).Default("0")
		table.Integer("timeout").Default(3600)
		table.Timestamps()
		table.Unique("backupable_type", "backupable_id")
	})
}
