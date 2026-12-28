package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDomainPortOverridesToApplicationPreviewsTable(ctx context.Context) error {
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.JSON("domain_port_overrides").Nullable()
	})
}
