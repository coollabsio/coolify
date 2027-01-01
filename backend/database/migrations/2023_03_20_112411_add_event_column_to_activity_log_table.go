package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addEventColumnToActivityLogTable(ctx context.Context) error {
	return schema.Alter(ctx, "activity_log", func(table *schema.Blueprint) {
		table.String("event").Nullable()
	})
}
