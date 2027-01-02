package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createServiceTemplateRevisionsTable(ctx context.Context) error {
	return schema.Create(ctx, "service_template_revisions", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("service_id").Constrained().CascadeOnDelete()
		table.Text("docker_compose_raw")
		table.String("template_reference_hash").Nullable()
		table.Timestamps()
		table.Index("service_id", "id")
	})
}
