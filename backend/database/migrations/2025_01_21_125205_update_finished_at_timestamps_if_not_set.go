package migrations

import "context"

func updateFinishedAtTimestampsIfNotSet(ctx context.Context) error {
	if err := exec(ctx, `update "application_deployment_queues" set "finished_at" = updated_at where "finished_at" is null`); err != nil {
		return err
	}
	if err := exec(ctx, `update "scheduled_database_backup_executions" set "finished_at" = updated_at where "finished_at" is null`); err != nil {
		return err
	}
	return exec(ctx, `update "scheduled_task_executions" set "finished_at" = updated_at where "finished_at" is null`)
}
