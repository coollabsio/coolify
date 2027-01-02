package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createStandaloneMongodbsTable(ctx context.Context) error {
	return schema.Create(ctx, "standalone_mongodbs", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("description").Nullable()
		table.Text("mongo_conf").Nullable()
		table.Text("mongo_initdb_root_username").Default("root")
		table.Text("mongo_initdb_root_password")
		table.Text("mongo_initdb_database").Default("default")
		table.String("status").Default("exited")
		table.String("image").Default("mongo:7")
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
