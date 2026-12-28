package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsTwoFactorRequiredToTeamsTable(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("is_two_factor_required").Default(false)
	})
}
