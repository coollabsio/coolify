package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDismissedRecommendationsToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.JSON("dismissed_recommendations").Nullable()
	})
}
