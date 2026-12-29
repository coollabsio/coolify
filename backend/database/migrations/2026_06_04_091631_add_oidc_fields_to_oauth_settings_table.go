package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addOidcFieldsToOauthSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "oauth_settings", func(table *schema.Blueprint) {
		table.String("custom_label").Nullable()
		table.String("scopes").Nullable()
		table.Boolean("allow_registration").Default(true)
		table.Boolean("require_email_verified").Default(true)
		table.Boolean("use_pkce").Default(true)
		table.SmallInteger("clock_skew_seconds").Default(60)
	})
}
