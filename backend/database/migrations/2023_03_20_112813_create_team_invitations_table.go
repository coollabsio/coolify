package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTeamInvitationsTable(ctx context.Context) error {
	return schema.Create(ctx, "team_invitations", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.String("email")
		table.String("role").Default("member")
		table.String("link")
		table.String("via").Default("link")
		table.Timestamps()
		table.Unique("team_id", "email")
	})
}
