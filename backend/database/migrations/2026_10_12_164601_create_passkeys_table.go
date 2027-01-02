package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createPasskeysTable(ctx context.Context) error {
	if err := schema.Create(ctx, "passkeys", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.String("name")
		table.String("credential_id").Unique()
		table.JSON("credential")
		table.Timestamp("last_used_at").Nullable()
		table.Timestamps()
		table.Index("user_id")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "instance_settings", func(table *schema.Blueprint) {
		table.Boolean("is_passkey_enabled").Default(true)
	})
}
