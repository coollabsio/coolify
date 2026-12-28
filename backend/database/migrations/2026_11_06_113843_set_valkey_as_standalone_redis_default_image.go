package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func setValkeyAsStandaloneRedisDefaultImage(ctx context.Context) error {
	return schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.String("image").Default("valkey/valkey:9-alpine").Change()
	})
}
