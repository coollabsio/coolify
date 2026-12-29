package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDigitaloceanDropletFieldsToServersTable(ctx context.Context) error {
	if err := addMissing(ctx, "servers", "digitalocean_droplet_id", func(table *schema.Blueprint) {
		table.ForeignID("digitalocean_droplet_id").Nullable()
	}); err != nil {
		return err
	}
	return addMissing(ctx, "servers", "digitalocean_droplet_status", func(table *schema.Blueprint) {
		table.String("digitalocean_droplet_status").Nullable()
	})
}
