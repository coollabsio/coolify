package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addApplicationHttpBasicAuthFields(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Boolean("is_http_basic_auth_enabled").Default(false)
		table.String("http_basic_auth_username").Nullable()
		table.String("http_basic_auth_password").Nullable()
	})
}
