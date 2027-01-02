package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCreatedBeforeOauthIdentitiesToUsersTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Boolean("created_before_oauth_identities").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "users" set "created_before_oauth_identities" = true where "password" is null`)
}
