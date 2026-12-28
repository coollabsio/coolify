package migrations

import "context"

func encryptResendApiKeyInInstanceSettings(ctx context.Context) error {
	return encryptColumns("instance_settings", "resend_api_key")(newRun(ctx))
}
