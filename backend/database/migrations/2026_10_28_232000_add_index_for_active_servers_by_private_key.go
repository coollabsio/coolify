package migrations

import "context"

func addIndexForActiveServersByPrivateKey(ctx context.Context) error {
	return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_servers_private_key_id_active ON servers (private_key_id) WHERE deleted_at IS NULL`)
}
