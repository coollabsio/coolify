package migrations

import "context"

func addIndexForActiveGithubRunnerExecutions(ctx context.Context) error {
	return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_github_runner_executions_status_server_id ON github_runner_executions (status, server_id)`)
}
