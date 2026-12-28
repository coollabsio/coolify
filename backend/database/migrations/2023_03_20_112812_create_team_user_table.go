package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTeamUserTable(ctx context.Context) error {
	return schema.Create(ctx, "team_user", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id")
		table.ForeignID("user_id")
		table.String("role").Default("member")
		table.Timestamps()
		table.Unique("team_id", "user_id")
	})
}
