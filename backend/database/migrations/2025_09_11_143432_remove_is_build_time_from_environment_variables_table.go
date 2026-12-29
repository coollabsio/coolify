package migrations

import "context"

func removeIsBuildTimeFromEnvironmentVariablesTable(ctx context.Context) error {
	return exec(ctx, `alter table "environment_variables" drop column if exists "is_build_time"`)
}
