package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func dropWebhooksTable(ctx context.Context) error {
	return schema.DropIfExists(ctx, "webhooks")
}
