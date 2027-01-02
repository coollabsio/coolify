package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addWwwNonWwwRedirect(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Enum("redirect", "www", "non-www", "both").Default("both")
	})
}
