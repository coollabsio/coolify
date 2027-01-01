package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLicenseToInstanceSettings(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_resale_license_active").Default(false)
		table.Text("resale_license").Nullable()
	})
}
