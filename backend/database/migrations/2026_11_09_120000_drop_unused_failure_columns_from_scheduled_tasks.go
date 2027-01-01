package migrations

import "context"

func dropUnusedFailureColumnsFromScheduledTasks(ctx context.Context) error {
	if err := exec(ctx, `alter table "scheduled_tasks" drop column if exists "failure_count"`); err != nil {
		return err
	}
	return exec(ctx, `alter table "scheduled_tasks" drop column if exists "auto_disabled_at"`)
}
