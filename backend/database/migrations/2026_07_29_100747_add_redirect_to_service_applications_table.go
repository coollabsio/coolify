package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addRedirectToServiceApplicationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Enum("redirect", "www", "non-www", "both").Default("both")
	})
}
