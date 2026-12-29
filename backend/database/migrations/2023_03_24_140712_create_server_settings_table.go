package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createServerSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "server_settings", func(table *schema.Blueprint) {
		table.ID()
		table.Boolean("is_part_of_swarm").Default(false)
		table.Boolean("is_jump_server").Default(false)
		table.Boolean("is_build_server").Default(false)
		table.Boolean("is_reachable").Default(false)
		table.Boolean("is_usable").Default(false)
		table.ForeignID("server_id")
		table.Timestamps()
	})
}
