package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addForkPullRequestApproval(ctx context.Context) error {
	if err := schema.Alter(ctx, "application_settings", func(table *schema.Blueprint) {
		table.Boolean("is_pr_deployments_public_approval_required").Default(true)
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.Boolean("is_fork_pull_request").Nullable()
		table.String("pending_approval_commit").Nullable()
		table.String("approved_commit").Nullable()
		table.Timestamp("approved_at").Nullable()
	})
}
