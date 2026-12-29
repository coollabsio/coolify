package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTraefikOutdatedInfoToServersTable(ctx context.Context) error {
	return addMissing(ctx, "servers", "traefik_outdated_info", func(table *schema.Blueprint) {
		table.JSON("traefik_outdated_info").Nullable()
	})
}
