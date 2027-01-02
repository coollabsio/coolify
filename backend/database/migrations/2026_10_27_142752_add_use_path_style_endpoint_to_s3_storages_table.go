package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUsePathStyleEndpointToS3StoragesTable(ctx context.Context) error {
	return schema.Alter(ctx, "s3_storages", func(table *schema.Blueprint) {
		table.Boolean("use_path_style_endpoint").Default(true)
	})
}
