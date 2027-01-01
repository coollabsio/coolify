package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createBackupS3DestinationTables(ctx context.Context) error {
	if err := schema.Create(ctx, "scheduled_database_backup_s3_storage", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("scheduled_database_backup_id").Constrained().Name("db_backup_s3_storage_backup_fk").CascadeOnDelete()
		table.ForeignID("s3_storage_id").Constrained().Name("db_backup_s3_storage_storage_fk").CascadeOnDelete()
		table.Timestamps()
		table.Unique("scheduled_database_backup_id", "s3_storage_id").Name("db_backup_s3_storage_unique")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "scheduled_volume_backup_s3_storage", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("scheduled_volume_backup_id").Constrained().Name("volume_backup_s3_storage_backup_fk").CascadeOnDelete()
		table.ForeignID("s3_storage_id").Constrained().Name("volume_backup_s3_storage_storage_fk").CascadeOnDelete()
		table.Timestamps()
		table.Unique("scheduled_volume_backup_id", "s3_storage_id").Name("volume_backup_s3_storage_unique")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "database_backup_s3_replicas", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("execution_id").References("scheduled_database_backup_executions").Name("db_backup_s3_replicas_execution_fk").CascadeOnDelete()
		table.ForeignID("s3_storage_id").Nullable().Constrained().Name("db_backup_s3_replicas_storage_fk").NullOnDelete()
		table.Boolean("s3_uploaded").Nullable()
		table.Boolean("s3_storage_deleted").Default(false)
		table.Text("message").Nullable()
		table.Timestamps()
		table.Index("execution_id")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "volume_backup_s3_replicas", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("execution_id").References("scheduled_volume_backup_executions").Name("volume_backup_s3_replicas_execution_fk").CascadeOnDelete()
		table.ForeignID("s3_storage_id").Nullable().Constrained().Name("volume_backup_s3_replicas_storage_fk").NullOnDelete()
		table.Boolean("s3_uploaded").Nullable()
		table.Boolean("s3_storage_deleted").Default(false)
		table.Text("message").Nullable()
		table.Timestamps()
		table.Index("execution_id")
	}); err != nil {
		return err
	}
	if err := exec(ctx, `insert into "scheduled_database_backup_s3_storage" ("scheduled_database_backup_id", "s3_storage_id", "created_at", "updated_at") select "scheduled_database_backups"."id", "scheduled_database_backups"."s3_storage_id", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_database_backups" inner join "s3_storages" on "s3_storages"."id" = "scheduled_database_backups"."s3_storage_id"`); err != nil {
		return err
	}
	if err := exec(ctx, `insert into "scheduled_volume_backup_s3_storage" ("scheduled_volume_backup_id", "s3_storage_id", "created_at", "updated_at") select "id", "s3_storage_id", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_volume_backups" where "s3_storage_id" is not null`); err != nil {
		return err
	}
	if err := exec(ctx, `insert into "database_backup_s3_replicas" ("execution_id", "s3_storage_id", "s3_uploaded", "s3_storage_deleted", "created_at", "updated_at") select "scheduled_database_backup_executions"."id", "s3_storages"."id", "scheduled_database_backup_executions"."s3_uploaded", "scheduled_database_backup_executions"."s3_storage_deleted", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_database_backup_executions" inner join "scheduled_database_backups" on "scheduled_database_backups"."id" = "scheduled_database_backup_executions"."scheduled_database_backup_id" left join "s3_storages" on "s3_storages"."id" = "scheduled_database_backups"."s3_storage_id" where "scheduled_database_backup_executions"."s3_uploaded" is not null`); err != nil {
		return err
	}
	return exec(ctx, `insert into "volume_backup_s3_replicas" ("execution_id", "s3_storage_id", "s3_uploaded", "s3_storage_deleted", "created_at", "updated_at") select "id", "s3_storage_id", "s3_uploaded", "s3_storage_deleted", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_volume_backup_executions" where "s3_storage_id" is not null`)
}
