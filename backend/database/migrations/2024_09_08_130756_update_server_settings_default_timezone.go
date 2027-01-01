package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateServerSettingsDefaultTimezone(ctx context.Context) error {
	if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("server_timezone").Default("UTC").Change()
	}); err != nil {
		return err
	}
	return exec(ctx, `update "server_settings" set "server_timezone" = 'UTC' where "server_timezone" is null or "server_timezone" = ''`)
}
