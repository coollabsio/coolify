package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUuidToEnvironmentsTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "environments", func(table *schema.Blueprint) {
		table.String("uuid").Nullable().Unique()
	}); err != nil {
		return err
	}
	if err := exec(ctx, `update "environments" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24)`); err != nil {
		return err
	}
	return schema.Alter(ctx, "environments", func(table *schema.Blueprint) {
		table.String("uuid").Change()
	})
}
