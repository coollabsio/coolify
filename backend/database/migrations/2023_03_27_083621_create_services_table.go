package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createServicesTable(ctx context.Context) error {
	return schema.Create(ctx, "services", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("destination_type")
		table.ForeignID("destination_id")
		table.ForeignID("environment_id")
		table.Timestamps()
		table.Index("destination_type", "destination_id")
	})
}
