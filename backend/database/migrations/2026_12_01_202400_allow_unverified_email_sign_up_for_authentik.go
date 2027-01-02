package migrations

import "context"

func allowUnverifiedEmailSignUpForAuthentik(ctx context.Context) error {
	return exec(ctx, `update "oauth_settings" set "require_email_verified" = false where "provider" = 'authentik'`)
}
