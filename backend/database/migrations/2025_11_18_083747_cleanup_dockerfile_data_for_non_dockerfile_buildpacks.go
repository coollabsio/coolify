package migrations

import "context"

func cleanupDockerfileDataForNonDockerfileBuildpacks(ctx context.Context) error {
	return exec(ctx, `update "applications" set "dockerfile" = null, "dockerfile_location" = null, "dockerfile_target_build" = null, "custom_healthcheck_found" = false where "build_pack" != 'dockerfile'`)
}
