package migrations

import "context"

func closeLegacyEnqueuedScheduledJobDeliveries(ctx context.Context) error {
	return exec(ctx, `update "scheduled_job_deliveries" set "status" = 'skipped', "updated_at" = date_trunc('second', now()) where "status" = 'enqueued' and "enqueued_at" < date_trunc('second', now()) - interval '60 minutes'`)
}
