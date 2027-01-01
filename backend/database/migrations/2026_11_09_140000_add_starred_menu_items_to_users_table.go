package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStarredMenuItemsToUsersTable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.JSON("starred_menu_items").Nullable()
	})
}
