package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func removeWildcardDomainFromInstancesettings(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.DropColumn("wildcard_domain")
	})
}
