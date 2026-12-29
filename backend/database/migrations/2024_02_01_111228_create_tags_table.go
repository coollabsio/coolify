package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTagsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "tags", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name").Unique()
		table.ForeignID("team_id").Nullable().Constrained().CascadeOnDelete()
		table.Timestamps()
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "taggables", func(table *schema.Blueprint) {
		table.ForeignID("tag_id").Constrained().CascadeOnDelete()
		table.ForeignID("taggable_id")
		table.String("taggable_type")
		table.Unique("tag_id", "taggable_id", "taggable_type").Name("taggable_unique")
	})
}
