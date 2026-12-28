package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTeamsTable(ctx context.Context) error {
	return schema.Create(ctx, "teams", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("description").Nullable()
		table.Boolean("personal_team").Default(false)
		table.JSON("smtp").Nullable()
		table.JSON("smtp_notifications").Nullable()
		table.JSON("discord").Nullable()
		table.JSON("discord_notifications").Nullable()
		table.Timestamps()
	})
}
