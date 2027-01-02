package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func scopeSecretManagerTokensToEnvironments(ctx context.Context) error {
	// A token stays restricted when the last environment is deleted.
	if err := schema.Alter(ctx, "integration_tokens", func(table *schema.Blueprint) {
		table.Boolean("restrict_to_environments").Default(false)
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "environment_integration_token", func(table *schema.Blueprint) {
		table.ForeignID("environment_id").Constrained().CascadeOnDelete()
		table.ForeignID("integration_token_id").Constrained().CascadeOnDelete()
		table.Primary("integration_token_id", "environment_id")
	})
}
