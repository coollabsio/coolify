package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCanvasPositionToProjectsTable(ctx context.Context) error {
	return schema.Alter(ctx, "projects", func(table *schema.Blueprint) {
		table.JSON("canvas_position").Nullable()
	})
}
