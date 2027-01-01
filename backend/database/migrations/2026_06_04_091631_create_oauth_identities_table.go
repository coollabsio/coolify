package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createOauthIdentitiesTable(ctx context.Context) error {
	return schema.Create(ctx, "oauth_identities", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("provider")
		table.String("issuer")
		table.String("provider_user_id")
		table.String("email").Nullable().Index()
		table.JSON("raw_claims").Nullable()
		table.Timestamp("last_login_at").Nullable()
		table.Timestamps()
		table.Unique("provider", "issuer", "provider_user_id").Name("oauth_identity_provider_issuer_user_unique")
	})
}
