package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPersonalAccessTokensTable(ctx context.Context) error {
	return schema.Create(ctx, "personal_access_tokens", func(table *schema.Blueprint) {
		table.ID()
		table.String("tokenable_type")
		table.ForeignID("tokenable_id")
		table.String("name")
		table.String("token").Length(64).Unique()
		table.String("team_id")
		table.Text("abilities").Nullable()
		table.Timestamp("last_used_at").Nullable()
		table.Timestamp("expires_at").Nullable()
		table.Timestamps()
		table.Index("tokenable_type", "tokenable_id")
	})
}
