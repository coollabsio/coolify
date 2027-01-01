package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addUniqueIndexToAdditionalDestinationsTable(ctx context.Context) error {
	return schema.Alter(ctx, "additional_destinations", func(table *schema.Blueprint) {
		table.Unique("application_id", "server_id", "standalone_docker_id").Name("additional_destinations_application_server_docker_unique")
	})
}
