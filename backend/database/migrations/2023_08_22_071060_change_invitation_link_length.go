package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeInvitationLinkLength(ctx context.Context) error {
	return schema.Alter(ctx, "team_invitations", func(table *schema.Blueprint) {
		table.Text("link").Change()
	})
}
