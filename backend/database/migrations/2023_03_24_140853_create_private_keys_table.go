package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPrivateKeysTable(ctx context.Context) error {
	return schema.Create(ctx, "private_keys", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("description").Nullable()
		table.Text("private_key")
		table.Boolean("is_git_related").Default(false)
		table.ForeignID("team_id")
		table.Timestamps()
	})
}
