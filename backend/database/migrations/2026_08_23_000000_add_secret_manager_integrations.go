package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSecretManagerIntegrations(ctx context.Context) error {
	if err := schema.Alter(ctx, "integration_tokens", func(table *schema.Blueprint) {
		table.JSON("metadata").Nullable()
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "secret_manager_links", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("resourceable_type")
		table.ForeignID("resourceable_id")
		table.ForeignID("integration_token_id").Constrained().CascadeOnDelete()
		table.JSON("settings").Nullable()
		table.Timestamps()
		table.Unique("resourceable_type", "resourceable_id")
	})
}
