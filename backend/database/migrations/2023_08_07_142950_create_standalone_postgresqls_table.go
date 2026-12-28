package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createStandalonePostgresqlsTable(ctx context.Context) error {
	return schema.Create(ctx, "standalone_postgresqls", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("description").Nullable()
		table.String("postgres_user").Default("postgres")
		table.Text("postgres_password")
		table.String("postgres_db").Default("postgres")
		table.String("postgres_initdb_args").Nullable()
		table.String("postgres_host_auth_method").Nullable()
		table.JSON("init_scripts").Nullable()
		table.String("status").Default("exited")
		table.String("image").Default("postgres:15-alpine")
		table.Boolean("is_public").Default(false)
		table.Integer("public_port").Nullable()
		table.Text("ports_mappings").Nullable()
		table.String("limits_memory").Default("0")
		table.String("limits_memory_swap").Default("0")
		table.Integer("limits_memory_swappiness").Default(60)
		table.String("limits_memory_reservation").Default("0")
		table.String("limits_cpus").Default("0")
		table.String("limits_cpuset").Nullable().Default("0")
		table.Integer("limits_cpu_shares").Default(1024)
		table.Timestamp("started_at").Nullable()
		table.String("destination_type")
		table.ForeignID("destination_id")
		table.ForeignID("environment_id").Nullable()
		table.Timestamps()
		table.Index("destination_type", "destination_id")
	})
}
