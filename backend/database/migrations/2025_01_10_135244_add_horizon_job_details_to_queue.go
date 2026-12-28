package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addHorizonJobDetailsToQueue(ctx context.Context) error {
	return schema.Alter(ctx, "application_deployment_queues", func(table *schema.Blueprint) {
		table.String("horizon_job_id").Nullable()
		table.String("horizon_job_worker").Nullable()
	})
}
