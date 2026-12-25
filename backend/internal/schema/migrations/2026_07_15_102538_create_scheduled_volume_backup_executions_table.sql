create table "scheduled_volume_backup_executions" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "scheduled_volume_backup_id" bigint not null,
    "s3_storage_id" bigint null,
    "status" varchar(255) check ("status" in ('success', 'failed', 'running')) not null default 'running',
    "message" text null,
    "size" bigint not null default '0',
    "filename" text null,
    "stop_container_ids" json null,
    "stop_recovery_pending" boolean not null default '0',
    "s3_cleanup_pending" boolean not null default '0',
    "finished_at" timestamp(0) without time zone null,
    "local_storage_deleted" boolean not null default '0',
    "s3_storage_deleted" boolean not null default '0',
    "s3_uploaded" boolean null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_volume_backup_executions" add constraint "scheduled_volume_backup_executions_scheduled_volume_backup_id_foreign" foreign key ("scheduled_volume_backup_id") references "scheduled_volume_backups" ("id") on delete cascade;
alter table "scheduled_volume_backup_executions" add constraint "scheduled_volume_backup_executions_s3_storage_id_foreign" foreign key ("s3_storage_id") references "s3_storages" ("id") on delete set null;
create index "scheduled_volume_executions_backup_created_index" on "scheduled_volume_backup_executions" ("scheduled_volume_backup_id", "created_at");
alter table "scheduled_volume_backup_executions" add constraint "scheduled_volume_backup_executions_uuid_unique" unique ("uuid");
