package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeFqdnToLongerField(ctx context.Context) error {
	if err := schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("fqdn").Nullable().Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Text("fqdn").Nullable().Change()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Text("fqdn").Nullable().Change()
	})
}
