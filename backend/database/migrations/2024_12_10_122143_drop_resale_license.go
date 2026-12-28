package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func dropResaleLicense(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.DropColumn("is_resale_license_active", "resale_license")
	})
}
