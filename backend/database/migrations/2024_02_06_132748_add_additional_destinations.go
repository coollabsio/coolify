package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addAdditionalDestinations(ctx context.Context) error {
	if err := schema.Create(ctx, "additional_destinations", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("application_id").Constrained().CascadeOnDelete()
		table.ForeignID("server_id").Constrained().CascadeOnDelete()
		table.String("status").Default("exited")
		table.ForeignID("standalone_docker_id").Constrained().CascadeOnDelete()
		table.Timestamps()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "applications", func(table *schema.Blueprint) {
		table.DropColumn("additional_destinations")
	})
}
