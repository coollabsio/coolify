package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func applicationComposeVersions(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.String("compose_parsing_version").Default("1")
	})
}
