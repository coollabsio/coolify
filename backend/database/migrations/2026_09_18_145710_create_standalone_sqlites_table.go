package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createStandaloneSqlitesTable(ctx context.Context) error {
	return schema.Create(ctx, "standalone_sqlites", func(table *schema.Blueprint) {
		table.ID()
		table.String("uuid").Unique()
		table.String("name")
		table.String("description").Nullable()
		table.String("sqlite_databases").Default("database.sqlite")
		table.Boolean("is_log_drain_enabled").Default(false)
		table.Boolean("is_include_timestamps").Default(false)
		table.SoftDeletes()
		table.String("status").Default("exited")
		table.Integer("restart_count").Default(0)
		table.Timestamp("last_restart_at").Nullable()
		table.String("last_restart_type").Length(10).Nullable()
		table.String("image").Default("peakimages/sqlite:3.53.4-v0.1.0")
		table.Boolean("is_public").Default(false)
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
		table.String("config_hash").Nullable()
		table.Text("custom_docker_run_options").Nullable()
		table.Boolean("health_check_enabled").Default(true)
		table.Integer("health_check_interval").Default(15)
		table.Integer("health_check_timeout").Default(5)
		table.Integer("health_check_retries").Default(5)
		table.Integer("health_check_start_period").Default(5)
		table.Timestamps()
		table.Timestamp("last_online_at").Default(now())
		table.Index("destination_type", "destination_id")
	})
}
