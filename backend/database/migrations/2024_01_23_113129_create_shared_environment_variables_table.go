package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createSharedEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Create(ctx, "shared_environment_variables", func(table *schema.Blueprint) {
		table.ID()
		table.String("key")
		table.String("value").Nullable()
		table.Boolean("is_shown_once").Default(false)
		table.Enum("type", "team", "project", "environment").Default("team")
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.ForeignID("project_id").Nullable().Constrained().CascadeOnDelete()
		table.ForeignID("environment_id").Nullable().Constrained().CascadeOnDelete()
		table.Timestamps()
		table.Unique("key", "project_id", "team_id")
		table.Unique("key", "environment_id", "team_id")
	})
}
