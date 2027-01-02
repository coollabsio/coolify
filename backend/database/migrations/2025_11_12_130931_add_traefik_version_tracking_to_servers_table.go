package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTraefikVersionTrackingToServersTable(ctx context.Context) error {
	return addMissing(ctx, "servers", "detected_traefik_version", func(table *schema.Blueprint) {
		table.String("detected_traefik_version").Nullable()
	})
}
