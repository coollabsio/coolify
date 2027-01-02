package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createKubernetesTable(ctx context.Context) error {
	return schema.Create(ctx, "kubernetes", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Timestamps()
	})
}
