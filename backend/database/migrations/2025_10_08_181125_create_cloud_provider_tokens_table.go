package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createCloudProviderTokensTable(ctx context.Context) error {
	if has, err := schema.HasTable(ctx, "cloud_provider_tokens"); err != nil {
		return err
	} else if !has {
		if err := schema.Create(ctx, "cloud_provider_tokens", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignID("team_id").Constrained().CascadeOnDelete()
			table.String("provider")
			table.Text("token")
			table.String("name").Nullable()
			table.Timestamps()
		}); err != nil {
			return err
		}
		if err := exec(ctx, `create index if not exists "cloud_provider_tokens_team_id_provider_index" on "cloud_provider_tokens" ("team_id", "provider")`); err != nil {
			return err
		}
	}
	return nil
}
