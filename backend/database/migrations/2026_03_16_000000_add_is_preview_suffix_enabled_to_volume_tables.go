package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsPreviewSuffixEnabledToVolumeTables(ctx context.Context) error {
	if err := schema.Alter(ctx, "local_file_volumes", func(table *schema.Blueprint) {
		table.Boolean("is_preview_suffix_enabled").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "local_persistent_volumes", func(table *schema.Blueprint) {
		table.Boolean("is_preview_suffix_enabled").Default(true)
	})
}
