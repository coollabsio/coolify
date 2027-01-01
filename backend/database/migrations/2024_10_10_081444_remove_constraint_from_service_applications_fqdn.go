package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeConstraintFromServiceApplicationsFqdn(ctx context.Context) error {
	if err := schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.DropUnique("service_applications_fqdn_unique")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.DropUnique("applications_fqdn_unique")
	})
}
