package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createSessionsTable(ctx context.Context) error {
	return schema.Create(ctx, "sessions", func(table *schema.Blueprint) {
		table.String("id")
		table.ForeignID("user_id").Nullable().Index()
		table.String("ip_address").Length(45).Nullable()
		table.Text("user_agent").Nullable()
		table.Text("payload")
		table.Integer("last_activity").Index()
		table.Primary("id")
	})
}
