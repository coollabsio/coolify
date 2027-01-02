package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAutoJoinRootTeamToOauthSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "oauth_settings", func(table *schema.Blueprint) {
		table.Boolean("auto_join_root_team").Default(false)
	})
}
