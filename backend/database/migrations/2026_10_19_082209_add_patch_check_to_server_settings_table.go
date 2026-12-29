package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPatchCheckToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("patch_check_frequency").Nullable()
		table.JSON("patch_check_result").Nullable()
		table.Text("patch_check_error").Nullable()
		table.Timestamp("patch_checked_at").Nullable()
	})
}
