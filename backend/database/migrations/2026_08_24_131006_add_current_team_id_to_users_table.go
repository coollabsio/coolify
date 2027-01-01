package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCurrentTeamIdToUsersTable(ctx context.Context) error {
	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.ForeignID("current_team_id").Nullable()
	})
}
