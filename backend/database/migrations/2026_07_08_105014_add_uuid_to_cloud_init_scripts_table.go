package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUuidToCloudInitScriptsTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "cloud_init_scripts", func(table *schema.Blueprint) {
		table.String("uuid").Nullable().Unique()
	}); err != nil {
		return err
	}
	return exec(ctx, `update "cloud_init_scripts" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24)`)
}
