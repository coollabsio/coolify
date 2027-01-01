package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCmdHealthcheckToApplicationsTable(ctx context.Context) error {
	if err := addMissing(ctx, "applications", "health_check_type", func(table *schema.Blueprint) {
		table.Text("health_check_type").Default("http")
	}); err != nil {
		return err
	}
	return addMissing(ctx, "applications", "health_check_command", func(table *schema.Blueprint) {
		table.Text("health_check_command").Nullable()
	})
}
