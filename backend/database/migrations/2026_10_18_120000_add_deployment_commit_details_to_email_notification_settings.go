package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDeploymentCommitDetailsToEmailNotificationSettings(ctx context.Context) error {
	return addMissing(ctx, "email_notification_settings", "deployment_commit_details_email_notifications", func(table *schema.Blueprint) {
		table.Boolean("deployment_commit_details_email_notifications").Default(false)
	})
}
