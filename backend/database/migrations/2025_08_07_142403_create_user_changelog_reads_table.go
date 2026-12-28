package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createUserChangelogReadsTable(ctx context.Context) error {
	return schema.Create(ctx, "user_changelog_reads", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("release_tag").Index()
		table.Timestamp("read_at")
		table.Timestamps()
		table.Unique("user_id", "release_tag")
		table.Index("user_id")
	})
}
