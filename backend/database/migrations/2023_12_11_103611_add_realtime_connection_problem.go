package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRealtimeConnectionProblem(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("is_notification_realtime_enabled").Default(true)
	})
}
