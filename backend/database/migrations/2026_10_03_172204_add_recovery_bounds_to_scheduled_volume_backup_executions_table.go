package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRecoveryBoundsToScheduledVolumeBackupExecutionsTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_volume_backup_executions", func(table *schema.Blueprint) {
		table.TimestampTZ("recovery_last_attempt_at").Nullable()
		table.String("recovery_error").Length(32).Nullable()
		table.Boolean("recovery_needs_attention").Default(false)
		table.Index("stop_recovery_pending", "s3_cleanup_pending", "recovery_needs_attention").Name("scheduled_volume_executions_recovery_index")
	})
}
