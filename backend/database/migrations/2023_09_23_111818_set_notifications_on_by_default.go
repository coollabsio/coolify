package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func setNotificationsOnByDefault(ctx context.Context) error {
	return schema.Alter(ctx, "teams", func(table *schema.Blueprint) {
		table.Boolean("smtp_notifications_deployments").Default(true).Change()
		table.Boolean("smtp_notifications_status_changes").Default(true).Change()
	})
}
