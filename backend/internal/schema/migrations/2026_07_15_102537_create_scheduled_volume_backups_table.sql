create table "scheduled_volume_backups" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "backupable_type" varchar(255) not null,
    "backupable_id" bigint not null,
    "team_id" bigint not null,
    "s3_storage_id" bigint null,
    "frequency" varchar(255) not null,
    "enabled" boolean not null default '1',
    "save_s3" boolean not null default '0',
    "disable_local_backup" boolean not null default '0',
    "stop_during_backup" boolean not null default '0',
    "retention_amount_locally" integer not null default '7',
    "retention_days_locally" integer not null default '0',
    "retention_max_storage_locally" decimal(17, 7) not null default '0',
    "retention_amount_s3" integer not null default '7',
    "retention_days_s3" integer not null default '0',
    "retention_max_storage_s3" decimal(17, 7) not null default '0',
    "timeout" integer not null default '3600',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_volume_backups" add constraint "scheduled_volume_backups_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "scheduled_volume_backups" add constraint "scheduled_volume_backups_s3_storage_id_foreign" foreign key ("s3_storage_id") references "s3_storages" ("id") on delete set null;
alter table "scheduled_volume_backups" add constraint "scheduled_volume_backups_backupable_type_backupable_id_unique" unique ("backupable_type", "backupable_id");
alter table "scheduled_volume_backups" add constraint "scheduled_volume_backups_uuid_unique" unique ("uuid");
