package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createActivityLogTable(ctx context.Context) error {
	return schema.Create(ctx, "activity_log", func(table *schema.Blueprint) {
		table.ID()
		table.String("log_name").Nullable().Index()
		table.Text("description")
		table.String("subject_type").Nullable()
		table.ForeignID("subject_id").Nullable()
		table.String("causer_type").Nullable()
		table.ForeignID("causer_id").Nullable()
		table.JSON("properties").Nullable()
		table.Timestamps()
		table.Index("subject_type", "subject_id").Name("subject")
		table.Index("causer_type", "causer_id").Name("causer")
	})
}
