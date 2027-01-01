package migrations

import "context"

func addIndexesForTeamDeploymentsAndDockerCleanupHistory(ctx context.Context) error {
	if err := exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_applications_environment_id_all ON applications (environment_id)`); err != nil {
		return err
	}
	return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_docker_cleanup_executions_server_created_at ON docker_cleanup_executions (server_id, created_at DESC)`)
}
