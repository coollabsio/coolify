package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func dropWaitlistsTable(ctx context.Context) error {
	return schema.DropIfExists(ctx, "waitlists")
}
