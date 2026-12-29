package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addComposeParsingVersionToServices(ctx context.Context) error {
	return schema.Alter(ctx, "services", func(table *schema.Blueprint) {
		table.String("compose_parsing_version").Default("2")
	})
}
