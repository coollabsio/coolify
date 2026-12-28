package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addSshKeyFingerprintToPrivateKeysTable(ctx context.Context) error {
	if err := schema.Alter(ctx, "private_keys", func(table *schema.Blueprint) {
		table.String("fingerprint").Nullable()
	}); err != nil {
		return err
	}
	// PHP finds no fingerprint for the keys that exist: the migration before this one encrypted them.
	return nil
}
