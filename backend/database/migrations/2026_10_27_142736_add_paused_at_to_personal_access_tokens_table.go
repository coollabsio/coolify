package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addPausedAtToPersonalAccessTokensTable(ctx context.Context) error {
	return addMissing(ctx, "personal_access_tokens", "paused_at", func(table *schema.Blueprint) {
		table.Timestamp("paused_at").Nullable()
	})
}
