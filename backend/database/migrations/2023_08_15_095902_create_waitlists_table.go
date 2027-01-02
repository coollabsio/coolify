package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createWaitlistsTable(ctx context.Context) error {
	return schema.Create(ctx, "waitlists", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid")
		table.String("type")
		table.String("email").Unique()
		table.Boolean("verified").Default(false)
		table.Timestamps()
	})
}
