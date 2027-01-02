package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUseShellToScheduledTasksTable(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_tasks", func(table *schema.Blueprint) {
		table.Boolean("use_shell").Default(true)
	})
}
