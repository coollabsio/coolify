package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addKeepsProductionValuesToApplicationPreviewsTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Boolean("keeps_production_values").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "application_previews" set "keeps_production_values" = true`)
}
