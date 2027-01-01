package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCreatedByInvitationToUsersTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("created_by_invitation").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "users" set "created_by_invitation" = true where "password" is not null and "force_password_reset" = true and not exists (select 1 from "oauth_identities" where "oauth_identities"."user_id" = "users"."id")`)
}
