package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTrustedPublishersTable(ctx context.Context) error {
	if err := schema.Create(ctx, "trusted_publishers", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.ForeignID("team_id").Constrained().CascadeOnDelete()
		table.String("name")
		table.String("issuer").Index()
		table.String("audience")
		table.String("subject")
		table.JSON("claims").Nullable()
		table.JSON("abilities")
		table.JSON("scopes").Nullable()
		table.SmallInteger("token_ttl_minutes").Default(15)
		table.Timestamp("last_used_at").Nullable()
		table.Timestamps()
	}); err != nil {
		return err
	}
	if err := schema.Alter(ctx, "personal_access_tokens", func(table *schema.Blueprint) {
		table.ForeignID("trusted_publisher_id").Nullable().Constrained().CascadeOnDelete()
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "trusted_publisher_redemptions", func(table *schema.Blueprint) {
		table.ID()
		table.String("token_hash").Length(64).Unique()
		table.Timestamp("expires_at").Index()
	})
}
