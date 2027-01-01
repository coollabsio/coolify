package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addServerMetadataToServersTable(ctx context.Context) error {
	return addMissing(ctx, "servers", "server_metadata", func(table *schema.Blueprint) {
		table.JSON("server_metadata").Nullable()
	})
}
