package migrations

import "context"

func addApplicationIdIndexToApplicationSettingsTable(ctx context.Context) error {
	return exec(ctx, `create index if not exists "application_settings_application_id_index" on "application_settings" ("application_id")`)
}
