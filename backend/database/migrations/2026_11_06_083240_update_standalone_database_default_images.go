package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func updateStandaloneDatabaseDefaultImages(ctx context.Context) error {
	if err := schema.Alter(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.String("image").Default("postgres:18-alpine").Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_redis", func(table *schema.Blueprint) {
		table.String("image").Default("redis:8").Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.String("image").Default("mongo:9").Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mysqls", func(table *schema.Blueprint) {
		table.String("image").Default("mysql:9.7").Change()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "standalone_mariadbs", func(table *schema.Blueprint) {
		table.String("image").Default("mariadb:12.3").Change()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.String("image").Default("clickhouse/clickhouse-server:26.8").Change()
	})
}
