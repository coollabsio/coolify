package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func encryptInstanceSettingsEmailColumns(ctx context.Context) error {
	if err := schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Text("smtp_from_address").Nullable().Change()
		table.Text("smtp_from_name").Nullable().Change()
		table.Text("smtp_recipients").Nullable().Change()
		table.Text("smtp_host").Nullable().Change()
		table.Text("smtp_username").Nullable().Change()
	}); err != nil {
		return err
	}
	return encryptColumns("instance_settings", "smtp_from_address", "smtp_from_name", "smtp_recipients", "smtp_host", "smtp_username")(newRun(ctx))
}
