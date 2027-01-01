package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addNameToSecretManagerLinksTable(ctx context.Context) error {
	if err := addMissing(ctx, "secret_manager_links", "name", func(table *schema.Blueprint) {
		table.String("name").Default("default")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "secret_manager_links", func(table *schema.Blueprint) {
		table.DropUnique("secret_manager_links_resourceable_type_resourceable_id_unique")
		table.Unique("resourceable_type", "resourceable_id", "name")
	})
}
