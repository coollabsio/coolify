package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addProxyErrorPageToServersTable(ctx context.Context) error {
	return schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
		table.Text("proxy_error_page").Nullable()
	})
}
