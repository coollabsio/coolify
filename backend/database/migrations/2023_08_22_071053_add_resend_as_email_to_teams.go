package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addResendAsEmailToTeams(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("resend_enabled").Default(false)
		table.Text("resend_api_key").Nullable()
		table.Boolean("use_instance_email_settings").Default(false)
	})
}
