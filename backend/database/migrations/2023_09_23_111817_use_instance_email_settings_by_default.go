package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func useInstanceEmailSettingsByDefault(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("use_instance_email_settings").Default(true).Change()
	})
}
