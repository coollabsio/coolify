package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAuditEventsTable(ctx context.Context) error {
	return schema.Create(ctx, "audit_events", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id").Nullable()
		table.String("event")
		table.String("source").Length(32)
		table.String("action").Length(64)
		table.String("actor_type").Length(32)
		table.ForeignID("actor_id").Nullable()
		table.String("actor_name").Nullable()
		table.String("actor_email").Nullable()
		table.ForeignID("actor_token_id").Nullable()
		table.String("actor_token_name").Nullable()
		table.String("resource_type").Nullable()
		table.String("resource_uuid").Nullable()
		table.String("resource_name").Nullable()
		table.Text("description")
		table.JSON("metadata").Nullable()
		table.String("ip_address").Length(45).Nullable()
		table.String("user_agent").Length(200).Nullable()
		table.Timestamp("created_at").UseCurrent().Index()
		table.Index("team_id", "created_at", "id")
		table.Index("team_id", "action", "created_at", "id")
		table.Index("team_id", "source", "created_at", "id")
		table.Index("team_id", "resource_type", "resource_uuid", "created_at")
		table.Index("team_id", "actor_id", "created_at")
	})
}
