package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateStandalonePostgresqlDefaultImageTo19(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.String("image").Default("postgres:19-alpine").Change()
	})
}
