package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createSslCertificatesTable(ctx context.Context) error {
	return schema.Create(ctx, "ssl_certificates", func(table *schema.Blueprint) {
		table.ID()
		table.Text("ssl_certificate")
		table.Text("ssl_private_key")
		table.Text("configuration_dir").Nullable()
		table.Text("mount_path").Nullable()
		table.String("resource_type").Nullable()
		table.ForeignID("resource_id").Nullable()
		table.ForeignID("server_id").Constrained()
		table.Text("common_name")
		table.JSON("subject_alternative_names").Nullable()
		table.Timestamp("valid_until")
		table.Boolean("is_ca_certificate").Default(false)
		table.Timestamps()
	})
}
