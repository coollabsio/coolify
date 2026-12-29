package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func increaseDefaultVolumeBackupTimeout(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_volume_backups", func(table *schema.Blueprint) {
		table.Integer("timeout").Default(36000).Change()
	})
}
