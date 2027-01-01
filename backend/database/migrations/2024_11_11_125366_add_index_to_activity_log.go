package migrations

import "context"

func addIndexToActivityLog(ctx context.Context) error {
	return optional(ctx, func(ctx context.Context) error {
		if err := exec(ctx, `ALTER TABLE activity_log ALTER COLUMN properties TYPE jsonb USING properties::jsonb`); err != nil {
			return err
		}
		return exec(ctx, `CREATE INDEX idx_activity_type_uuid ON activity_log USING GIN (properties jsonb_path_ops)`)
	})
}
