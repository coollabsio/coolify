package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsPermanentRedirectEnabledToRedirectSettings(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_permanent_redirect_enabled").Default(false)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_permanent_redirect_enabled").Default(false)
	})
}
