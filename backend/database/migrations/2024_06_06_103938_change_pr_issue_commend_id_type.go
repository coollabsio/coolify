package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func changePrIssueCommendIdType(ctx context.Context) error {
	return schema.Alter(ctx, "application_previews", func(table *schema.Blueprint) {
		table.String("pull_request_issue_comment_id").Nullable().Change()
	})
}
