package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addStandaloneMysqlToEnvironmentVariablesTable(ctx context.Context) error {
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.ForeignID("standalone_mysql_id").Nullable()
		table.ForeignID("standalone_mariadb_id").Nullable()
	})
}
