package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAdditionalDestinationsToApps(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("additional_destinations").Nullable()
	})
}
