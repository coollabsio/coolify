package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func disableMongodbSslByDefault(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.Boolean("enable_ssl").Default(false).Change()
	})
}
