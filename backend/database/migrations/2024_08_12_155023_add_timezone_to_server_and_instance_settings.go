package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTimezoneToServerAndInstanceSettings(ctx context.Context) error {
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("server_timezone").Default("")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("instance_timezone").Default("UTC")
	})
}
