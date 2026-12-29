package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCanvasPositionToServersTable(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.JSON("canvas_position").Nullable()
	})
}
