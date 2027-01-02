package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addProxyLabelChooser(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.Boolean("generate_exact_labels").Default(false)
	})
}
