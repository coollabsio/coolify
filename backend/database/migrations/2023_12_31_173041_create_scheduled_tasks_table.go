package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createScheduledTasksTable(ctx context.Context) error {
	return schema.Create(ctx, "scheduled_tasks", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Boolean("enabled").Default(true)
		table.String("name")
		table.String("command")
		table.String("frequency")
		table.String("container").Nullable()
		table.Timestamps()
		table.ForeignID("application_id").Nullable()
		table.ForeignID("service_id").Nullable()
		table.ForeignID("team_id")
	})
}
