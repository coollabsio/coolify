package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDestinationToServicesTable(ctx context.Context) error {
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.String("destination_type").Nullable()
		table.ForeignID("destination_id").Nullable()
		table.Index("destination_type", "destination_id")
	})
}
