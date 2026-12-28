package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createScheduledVolumeBackupExecutionsTable(ctx context.Context) error {
	return schema.Create(ctx, "scheduled_volume_backup_executions", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("scheduled_volume_backup_id").Constrained().CascadeOnDelete()
		table.ForeignID("s3_storage_id").Nullable().Constrained().NullOnDelete()
		table.Enum("status", "success", "failed", "running").Default("running")
		table.Text("message").Nullable()
		table.BigInteger("size").Default(0)
		table.Text("filename").Nullable()
		table.JSON("stop_container_ids").Nullable()
		table.Boolean("stop_recovery_pending").Default(false)
		table.Boolean("s3_cleanup_pending").Default(false)
		table.Timestamp("finished_at").Nullable()
		table.Boolean("local_storage_deleted").Default(false)
		table.Boolean("s3_storage_deleted").Default(false)
		table.Boolean("s3_uploaded").Nullable()
		table.Timestamps()
		table.Index("scheduled_volume_backup_id", "created_at").Name("scheduled_volume_executions_backup_created_index")
	})
}
