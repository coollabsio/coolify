package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addValidationLogsToServers(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Text("validation_logs").Nullable()
	})
}
