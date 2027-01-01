package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSpecificSpaConfiguration(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_spa").Default(false)
	})
}
