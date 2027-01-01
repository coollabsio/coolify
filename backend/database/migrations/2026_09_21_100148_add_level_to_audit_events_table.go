package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLevelToAuditEventsTable(ctx context.Context) error {
	return schema.Alter(ctx, "audit_events", func(table *schema.Blueprint) {
		table.String("level").Length(16).Default("info").Index()
	})
}
