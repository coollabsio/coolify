package migrations

import "context"

func optimizeActivityLogIndexes(ctx context.Context) error {
	if err := optional(ctx, func(ctx context.Context) error {
		return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_activity_type_uuid_created_at ON activity_log ((properties->>'type_uuid'), created_at DESC)`)
	}); err != nil {
		return err
	}
	return optional(ctx, func(ctx context.Context) error {
		return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_activity_properties_status ON activity_log ((properties->>'status'))`)
	})
}
