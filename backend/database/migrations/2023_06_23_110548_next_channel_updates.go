package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func nextChannelUpdates(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("next_channel").Default(false)
	})
}
