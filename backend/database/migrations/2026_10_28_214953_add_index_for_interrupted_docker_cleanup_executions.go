package migrations

import "context"

func addIndexForInterruptedDockerCleanupExecutions(ctx context.Context) error {
	return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_docker_cleanup_executions_unfinished_status_created ON docker_cleanup_executions (status, created_at) WHERE finished_at IS NULL`)
}
