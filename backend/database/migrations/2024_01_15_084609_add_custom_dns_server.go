package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCustomDnsServer(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_dns_validation_enabled").Default(true)
		table.String("custom_dns_servers").Nullable().Default("1.1.1.1")
	})
}
