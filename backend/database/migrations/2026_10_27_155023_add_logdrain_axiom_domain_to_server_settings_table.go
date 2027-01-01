package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLogdrainAxiomDomainToServerSettingsTable(ctx context.Context) error {
	return schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
		table.String("logdrain_axiom_domain").Nullable().Default("us-east-1.aws.edge.axiom.co")
	})
}
