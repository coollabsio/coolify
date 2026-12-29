package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeDestinationFromServicesTable(ctx context.Context) error {
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.DropColumn("destination_type", "destination_id")
	})
}
