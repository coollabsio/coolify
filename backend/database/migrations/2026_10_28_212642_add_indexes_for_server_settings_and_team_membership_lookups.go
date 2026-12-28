package migrations

import "context"

func addIndexesForServerSettingsAndTeamMembershipLookups(ctx context.Context) error {
	if err := exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_server_settings_server_id ON server_settings (server_id)`); err != nil {
		return err
	}
	return exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_team_user_user_id ON team_user (user_id)`)
}
