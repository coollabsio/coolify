package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHetznerServerIdToServersTable(ctx context.Context) error {
	return addMissing(ctx, "servers", "hetzner_server_id", func(table *schema.Blueprint) {
		table.ForeignID("hetzner_server_id").Nullable()
	})
}
