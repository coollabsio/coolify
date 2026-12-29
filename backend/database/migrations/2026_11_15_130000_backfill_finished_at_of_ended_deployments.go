package migrations

import "context"

func backfillFinishedAtOfEndedDeployments(ctx context.Context) error {
	return exec(ctx, `update "application_deployment_queues" set "finished_at" = updated_at where "finished_at" is null and "status" in ('finished', 'failed', 'cancelled-by-user', 'skipped')`)
}
