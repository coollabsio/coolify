package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeDefaultRedirectFromInstanceSettings(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.DropColumn("default_redirect_404")
	})
}
