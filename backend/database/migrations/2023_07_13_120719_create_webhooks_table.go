package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createWebhooksTable(ctx context.Context) error {
	return schema.Create(ctx, "webhooks", func(table *schema.Blueprint) {
		table.ID()
		table.Enum("status", "pending", "success", "failed").Default("pending")
		table.Enum("type", "github", "gitlab", "bitbucket", "lemonsqueezy")
		table.Text("payload")
		table.Text("failure_reason").Nullable()
		table.Timestamps()
	})
}
