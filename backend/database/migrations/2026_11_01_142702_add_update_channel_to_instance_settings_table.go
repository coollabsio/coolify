package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUpdateChannelToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("update_channel").Default("stable")
		table.String("update_custom_tag").Nullable()
		table.String("previous_update_channel").Nullable()
	})
}
