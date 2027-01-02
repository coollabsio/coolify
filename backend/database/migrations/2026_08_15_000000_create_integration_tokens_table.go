package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createIntegrationTokensTable(ctx context.Context) error {
	return schema.Create(ctx, "integration_tokens", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.String("provider")
		table.String("name")
		table.Text("token")
		table.JSON("capabilities")
		table.Timestamps()
		table.Index("team_id", "provider")
	})
}
