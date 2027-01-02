package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addVultrInstanceFieldsToServersTable(ctx context.Context) error {
	if err := addMissing(ctx, "servers", "vultr_instance_id", func(table *schema.Blueprint) {
		table.String("vultr_instance_id").Nullable()
	}); err != nil {
		return err
	}
	return addMissing(ctx, "servers", "vultr_instance_status", func(table *schema.Blueprint) {
		table.String("vultr_instance_status").Nullable()
	})
}
