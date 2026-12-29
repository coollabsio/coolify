package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func dropKubernetesTable(ctx context.Context) error {
	return schema.DropIfExists(ctx, "kubernetes")
}
