package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDumpAllToStandalonePostgresqls(ctx context.Context) error {
	return schema.Alter(ctx, "scheduled_database_backups", func(table *schema.Blueprint) {
		table.Boolean("dump_all").Default(false)
	})
}
