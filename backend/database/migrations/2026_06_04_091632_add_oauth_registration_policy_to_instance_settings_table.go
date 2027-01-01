package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addOauthRegistrationPolicyToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("disable_registration_when_oauth_enabled").Default(false)
	})
}
