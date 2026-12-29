package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomConfigStandalonePostgresql(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.Text("postgres_conf").Nullable()
		table.String("image").Default("postgres:16-alpine").Change()
	})
}
