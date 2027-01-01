package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUsesLegacyEscapingToEnvironmentVariablesTable(ctx context.Context) error {
	if err := addMissing(ctx, "environment_variables", "uses_legacy_escaping", func(table *schema.Blueprint) {
		table.Boolean("uses_legacy_escaping").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("uses_legacy_escaping").Default(false).Change()
	})
}
