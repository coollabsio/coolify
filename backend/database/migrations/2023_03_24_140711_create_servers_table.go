package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createServersTable(ctx context.Context) error {
	return schema.Create(ctx, "servers", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("description").Nullable()
		table.String("ip")
		table.Integer("port").Default(22)
		table.String("user").Default("root")
		table.ForeignID("team_id")
		table.ForeignID("private_key_id")
		table.JSON("proxy").Nullable()
		table.Timestamps()
	})
}
