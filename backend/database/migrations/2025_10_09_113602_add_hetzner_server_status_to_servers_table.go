package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHetznerServerStatusToServersTable(ctx context.Context) error {
	return addMissing(ctx, "servers", "hetzner_server_status", func(table *schema.Blueprint) {
		table.String("hetzner_server_status").Nullable()
	})
}
