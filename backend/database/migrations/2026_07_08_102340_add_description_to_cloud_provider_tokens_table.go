package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDescriptionToCloudProviderTokensTable(ctx context.Context) error {
	return schema.Alter(ctx, "cloud_provider_tokens", func(table *schema.Blueprint) {
		table.Text("description").Nullable()
	})
}
