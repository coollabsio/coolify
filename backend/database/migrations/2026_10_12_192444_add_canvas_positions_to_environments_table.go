package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCanvasPositionsToEnvironmentsTable(ctx context.Context) error {
	return schema.Alter(ctx, "environments", func(table *schema.Blueprint) {
		table.JSON("canvas_positions").Nullable()
	})
}
