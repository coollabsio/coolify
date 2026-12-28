package migrations

import "context"

func addIndexForApplicationDeploymentHistory(ctx context.Context) error {
	return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_deployment_queues_app_created_id ON application_deployment_queues (application_id, created_at DESC, id DESC)`)
}
