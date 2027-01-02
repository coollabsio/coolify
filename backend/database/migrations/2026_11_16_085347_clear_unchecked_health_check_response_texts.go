package migrations

import "context"

func clearUncheckedHealthCheckResponseTexts(ctx context.Context) error {
	return exec(ctx, `update "applications" set "health_check_response_text" = null where "health_check_response_text" is not null`)
}
