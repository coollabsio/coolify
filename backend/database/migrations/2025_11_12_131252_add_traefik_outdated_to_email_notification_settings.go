package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addTraefikOutdatedToEmailNotificationSettings(ctx context.Context) error {
	return addMissing(ctx, "email_notification_settings", "traefik_outdated_email_notifications", func(table *schema.Blueprint) {
		table.Boolean("traefik_outdated_email_notifications").Default(true)
	})
}
