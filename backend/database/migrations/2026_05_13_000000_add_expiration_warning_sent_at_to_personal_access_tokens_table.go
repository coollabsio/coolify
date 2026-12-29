package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addExpirationWarningSentAtToPersonalAccessTokensTable(ctx context.Context) error {
	return schema.Alter(ctx, "personal_access_tokens", func(table *schema.Blueprint) {
		table.Timestamp("api_token_expiration_warning_sent_at").Nullable()
		table.Index("expires_at", "api_token_expiration_warning_sent_at").Name("personal_access_tokens_expiration_warning_index")
	})
}
