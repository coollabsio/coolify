package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func turnOffUserCreationForNonOidcOauthProviders(ctx context.Context) error {
	if err := schema.Alter(ctx, "oauth_settings", func(table *schema.Blueprint) {
		table.Boolean("allow_registration").Default(false).Change()
	}); err != nil {
		return err
	}
	return exec(ctx, `update "oauth_settings" set "allow_registration" = false, "updated_at" = date_trunc('second', now()) where "provider" != 'oidc'`)
}
