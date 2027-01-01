package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsDomainRemovedToServiceApplications(ctx context.Context) error {
	return schema.Alter(ctx, "service_applications", func(table *schema.Blueprint) {
		table.Boolean("is_domain_removed").Default(false)
	})
}
