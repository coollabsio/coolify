package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSkipTlsVerificationToS3StoragesTable(ctx context.Context) error {
	return schema.Alter(ctx, "s3_storages", func(table *schema.Blueprint) {
		table.Boolean("skip_tls_verification").Default(false)
	})
}
