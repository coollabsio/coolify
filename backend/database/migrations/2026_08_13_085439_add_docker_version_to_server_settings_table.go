package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addDockerVersionToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("docker_version").Nullable()
		table.Timestamp("docker_version_checked_at").Nullable()
		table.String("compose_version").Nullable()
		table.Timestamp("compose_version_checked_at").Nullable()
	})
}
