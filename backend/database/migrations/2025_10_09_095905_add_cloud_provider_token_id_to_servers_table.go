package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addCloudProviderTokenIdToServersTable(ctx context.Context) error {
	if has, err := schema.HasColumn(ctx, "servers", "cloud_provider_token_id"); err != nil {
		return err
	} else if !has {
		if err := addMissing(ctx, "servers", "cloud_provider_token_id", func(table *schema.Blueprint) {
			table.ForeignID("cloud_provider_token_id").Nullable()
		}); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "servers", func(table *schema.Blueprint) {
			table.Foreign("cloud_provider_token_id").References("cloud_provider_tokens").NullOnDelete()
		}); err != nil {
			return err
		}
	}
	return nil
}
