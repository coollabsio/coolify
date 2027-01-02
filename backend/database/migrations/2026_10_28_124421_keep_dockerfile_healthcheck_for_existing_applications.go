package migrations

import "context"

func keepDockerfileHealthcheckForExistingApplications(ctx context.Context) error {
	return exec(ctx, `update "applications" set "health_check_enabled" = false where "custom_healthcheck_found" = true and "health_check_enabled" = true`)
}
