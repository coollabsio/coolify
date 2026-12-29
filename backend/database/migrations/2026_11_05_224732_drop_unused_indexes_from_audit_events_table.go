package migrations

import "context"

func dropUnusedIndexesFromAuditEventsTable(ctx context.Context) error {
	if err := exec(ctx, `drop index if exists "audit_events_level_index"`); err != nil {
		return err
	}
	return exec(ctx, `drop index if exists "audit_events_team_id_resource_type_resource_uuid_created_at_index"`)
}
