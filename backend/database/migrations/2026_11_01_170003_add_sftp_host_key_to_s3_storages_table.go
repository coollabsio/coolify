package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSftpHostKeyToS3StoragesTable(ctx context.Context) error {
	return schema.Alter(ctx, "s3_storages", func(table *schema.Blueprint) {
		table.Text("sftp_host_key").Nullable()
	})
}
