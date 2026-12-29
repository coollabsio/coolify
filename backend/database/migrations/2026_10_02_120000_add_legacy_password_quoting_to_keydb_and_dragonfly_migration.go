package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLegacyPasswordQuotingToKeydbAndDragonfly(ctx context.Context) error {
	if err := schema.Alter(ctx, "standalone_keydbs", func(table *schema.Blueprint) {
		table.Boolean("legacy_password_quoting").Default(false)
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "standalone_keydbs" set "legacy_password_quoting" = true`); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_dragonflies", func(table *schema.Blueprint) {
		table.Boolean("legacy_password_quoting").Default(false)
	}); err != nil {
		return err
	}
	return exec(ctx, `update "standalone_dragonflies" set "legacy_password_quoting" = true`)
}
