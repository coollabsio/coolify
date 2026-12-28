package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateS3StoragesTable(ctx context.Context) error {
	return schema.Alter(ctx, "s3_storages", func(table *schema.Blueprint) {
		table.Boolean("is_usable").Default(false)
		table.Boolean("unusable_email_sent").Default(false)
	})
}
