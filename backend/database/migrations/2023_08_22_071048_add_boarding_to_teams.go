package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addBoardingToTeams(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("show_boarding").Default(false)
	})
}
