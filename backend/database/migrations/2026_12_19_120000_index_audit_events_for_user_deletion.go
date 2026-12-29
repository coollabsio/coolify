package migrations

import "context"

func indexAuditEventsForUserDeletion(ctx context.Context) error {
	if err := optional(ctx, func(ctx context.Context) error {
		return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_audit_events_user_actor ON audit_events (actor_id, id) WHERE actor_type = 'user'`)
	}); err != nil {
		return err
	}
	return optional(ctx, func(ctx context.Context) error {
		return exec(ctx, `
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_audit_events_user_references ON audit_events USING gin (
                ((metadata->'member_id')::jsonb) jsonb_path_ops,
                ((metadata->'target_user_id')::jsonb) jsonb_path_ops,
                ((metadata->'deleted_user_id')::jsonb) jsonb_path_ops
            ) WHERE metadata->'member_id' IS NOT NULL
                 OR metadata->'target_user_id' IS NOT NULL
                 OR metadata->'deleted_user_id' IS NOT NULL
`)
	})
}
