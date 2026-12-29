package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUseBuildSecretsToApplicationSettings(ctx context.Context) error {
	return schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("use_build_secrets").Default(false)
	})
}
