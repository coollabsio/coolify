package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsValidatingToServersTable(ctx context.Context) error {
	return addMissing(ctx, "servers", "is_validating", func(table *schema.Blueprint) {
		table.Boolean("is_validating").Default(false)
	})
}
