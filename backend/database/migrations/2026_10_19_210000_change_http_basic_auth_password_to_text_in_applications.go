package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changeHttpBasicAuthPasswordToTextInApplications(ctx context.Context) error {
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.Text("http_basic_auth_password").Nullable().Change()
	})
}
