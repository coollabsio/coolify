package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createStandaloneClickhousesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "standalone_clickhouses", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("description").Nullable()
		table.String("clickhouse_admin_user").Default("default")
		table.Text("clickhouse_admin_password")
		table.Boolean("is_log_drain_enabled").Default(false)
		table.Boolean("is_include_timestamps").Default(false)
		table.SoftDeletes()
		table.String("status").Default("exited")
		table.String("image").Default("bitnami/clickhouse")
		table.Boolean("is_public").Default(false)
		table.Integer("public_port").Nullable()
		table.Text("ports_mappings").Nullable()
		table.String("limits_memory").Default("0")
		table.String("limits_memory_swap").Default("0")
		table.Integer("limits_memory_swappiness").Default(60)
		table.String("limits_memory_reservation").Default("0")
		table.String("limits_cpus").Default("0")
		table.String("limits_cpuset").Nullable()
		table.Integer("limits_cpu_shares").Default(1024)
		table.Timestamp("started_at").Nullable()
		table.String("destination_type")
		table.ForeignID("destination_id")
		table.ForeignID("environment_id").Nullable()
		table.Timestamps()
		table.Index("destination_type", "destination_id")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.ForeignID("standalone_clickhouse_id").Nullable()
	})
}
