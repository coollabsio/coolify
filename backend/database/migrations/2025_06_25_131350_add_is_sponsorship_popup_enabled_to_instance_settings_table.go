package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addIsSponsorshipPopupEnabledToInstanceSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_sponsorship_popup_enabled").Default(true)
	})
}
