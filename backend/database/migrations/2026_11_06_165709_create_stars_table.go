package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createStarsTable(ctx context.Context) error {
	return schema.Create(ctx, "stars", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("starrable_type")
		table.ForeignID("starrable_id")
		table.Integer("position").Default(0)
		table.Timestamps()
		table.Index("starrable_type", "starrable_id")
		table.Unique("user_id", "starrable_type", "starrable_id")
	})
}
