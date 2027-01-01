package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUuidToCloudProviderTokens(ctx context.Context) error {
	if has, err := schema.HasColumn(ctx, "cloud_provider_tokens", "uuid"); err != nil {
		return err
	} else if !has {
		if err := addMissing(ctx, "cloud_provider_tokens", "uuid", func(table *schema.Blueprint) {
			table.String("uuid").Nullable()
		}); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "cloud_provider_tokens", func(table *schema.Blueprint) {
			table.Unique("uuid")
		}); err != nil {
			return err
		}
		if err := exec(ctx, `update "cloud_provider_tokens" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24)`); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "cloud_provider_tokens", func(table *schema.Blueprint) {
			table.String("uuid").Change()
		}); err != nil {
			return err
		}
	}
	return nil
}
