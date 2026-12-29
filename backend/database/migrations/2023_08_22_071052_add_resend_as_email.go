package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addResendAsEmail(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("resend_enabled").Default(false)
		table.Text("resend_api_key").Nullable()
	})
}
