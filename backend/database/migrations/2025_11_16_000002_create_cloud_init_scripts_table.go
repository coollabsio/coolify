package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createCloudInitScriptsTable(ctx context.Context) error {
	if has, err := schema.HasTable(ctx, "cloud_init_scripts"); err != nil {
		return err
	} else if !has {
		if err := schema.Create(ctx, "cloud_init_scripts", func(table *schema.Blueprint) {
			table.ID()
			table.ForeignID("team_id").Constrained().CascadeOnDelete()
			table.String("name")
			table.Text("script")
			table.Timestamps()
		}); err != nil {
			return err
		}
	}
	return nil
}
