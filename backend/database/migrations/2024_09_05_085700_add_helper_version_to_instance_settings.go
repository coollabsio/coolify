package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHelperVersionToInstanceSettings(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.String("helper_version").Default("1.0.0")
	})
}
