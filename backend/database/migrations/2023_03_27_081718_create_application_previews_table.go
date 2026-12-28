package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createApplicationPreviewsTable(ctx context.Context) error {
	return schema.Create(ctx, "application_previews", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.Integer("pull_request_id")
		table.String("pull_request_html_url")
		table.Integer("pull_request_issue_comment_id").Nullable()
		table.String("fqdn").Nullable().Unique()
		table.String("status").Default("exited")
		table.ForeignID("application_id")
		table.Timestamps()
	})
}
