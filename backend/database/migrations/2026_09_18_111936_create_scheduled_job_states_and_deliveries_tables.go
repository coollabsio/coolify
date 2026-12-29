package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createScheduledJobStatesAndDeliveriesTables(ctx context.Context) error {
	if err := schema.Create(ctx, "scheduled_job_states", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("schedule_key").Unique()
		table.TimestampTZ("last_scheduled_for").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "scheduled_job_deliveries", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("schedule_key")
		table.TimestampTZ("scheduled_for")
		table.String("job_type")
		table.ForeignID("resource_id")
		table.JSON("payload").Nullable()
		table.String("status").Default("pending")
		table.String("claim_token").Nullable()
		table.TimestampTZ("enqueued_at").Nullable()
		table.TimestampTZ("started_at").Nullable()
		table.Timestamps()
		table.Unique("schedule_key", "scheduled_for")
		table.Index("status", "created_at")
	})
}
