package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeUniqueFromTagNames(ctx context.Context) error {
	return schema.Alter(ctx, "tags", func(table *schema.Blueprint) {
		table.DropUnique("tags_name_unique")
	})
}
