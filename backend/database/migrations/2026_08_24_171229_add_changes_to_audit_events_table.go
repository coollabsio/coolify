package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addChangesToAuditEventsTable(ctx context.Context) error {
	return schema.Alter(ctx, "audit_events", func(table *schema.Blueprint) {
		table.Text("changes").Nullable()
	})
}
