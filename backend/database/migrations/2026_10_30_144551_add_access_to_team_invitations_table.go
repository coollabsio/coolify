package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAccessToTeamInvitationsTable(ctx context.Context) error {
	return addMissing(ctx, "team_invitations", "access", func(table *schema.Blueprint) {
		table.JSON("access").Nullable()
	})
}
