create table "scheduled_database_backup_s3_storage" (
    "id" bigserial not null primary key,
    "scheduled_database_backup_id" bigint not null,
    "s3_storage_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_database_backup_s3_storage" add constraint "db_backup_s3_storage_backup_fk" foreign key ("scheduled_database_backup_id") references "scheduled_database_backups" ("id") on delete cascade;
alter table "scheduled_database_backup_s3_storage" add constraint "db_backup_s3_storage_storage_fk" foreign key ("s3_storage_id") references "s3_storages" ("id") on delete cascade;
alter table "scheduled_database_backup_s3_storage" add constraint "db_backup_s3_storage_unique" unique ("scheduled_database_backup_id", "s3_storage_id");
create table "scheduled_volume_backup_s3_storage" (
    "id" bigserial not null primary key,
    "scheduled_volume_backup_id" bigint not null,
    "s3_storage_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_volume_backup_s3_storage" add constraint "volume_backup_s3_storage_backup_fk" foreign key ("scheduled_volume_backup_id") references "scheduled_volume_backups" ("id") on delete cascade;
alter table "scheduled_volume_backup_s3_storage" add constraint "volume_backup_s3_storage_storage_fk" foreign key ("s3_storage_id") references "s3_storages" ("id") on delete cascade;
alter table "scheduled_volume_backup_s3_storage" add constraint "volume_backup_s3_storage_unique" unique ("scheduled_volume_backup_id", "s3_storage_id");
create table "database_backup_s3_replicas" (
    "id" bigserial not null primary key,
    "execution_id" bigint not null,
    "s3_storage_id" bigint null,
    "s3_uploaded" boolean null,
    "s3_storage_deleted" boolean not null default '0',
    "message" text null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "database_backup_s3_replicas" add constraint "db_backup_s3_replicas_execution_fk" foreign key ("execution_id") references "scheduled_database_backup_executions" ("id") on delete cascade;
alter table "database_backup_s3_replicas" add constraint "db_backup_s3_replicas_storage_fk" foreign key ("s3_storage_id") references "s3_storages" ("id") on delete set null;
create index "database_backup_s3_replicas_execution_id_index" on "database_backup_s3_replicas" ("execution_id");
create table "volume_backup_s3_replicas" (
    "id" bigserial not null primary key,
    "execution_id" bigint not null,
    "s3_storage_id" bigint null,
    "s3_uploaded" boolean null,
    "s3_storage_deleted" boolean not null default '0',
    "message" text null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "volume_backup_s3_replicas" add constraint "volume_backup_s3_replicas_execution_fk" foreign key ("execution_id") references "scheduled_volume_backup_executions" ("id") on delete cascade;
alter table "volume_backup_s3_replicas" add constraint "volume_backup_s3_replicas_storage_fk" foreign key ("s3_storage_id") references "s3_storages" ("id") on delete set null;
create index "volume_backup_s3_replicas_execution_id_index" on "volume_backup_s3_replicas" ("execution_id");
insert into "scheduled_database_backup_s3_storage" ("scheduled_database_backup_id", "s3_storage_id", "created_at", "updated_at") select "scheduled_database_backups"."id", "scheduled_database_backups"."s3_storage_id", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_database_backups" inner join "s3_storages" on "s3_storages"."id" = "scheduled_database_backups"."s3_storage_id";
insert into "scheduled_volume_backup_s3_storage" ("scheduled_volume_backup_id", "s3_storage_id", "created_at", "updated_at") select "id", "s3_storage_id", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_volume_backups" where "s3_storage_id" is not null;
insert into "database_backup_s3_replicas" ("execution_id", "s3_storage_id", "s3_uploaded", "s3_storage_deleted", "created_at", "updated_at") select "scheduled_database_backup_executions"."id", "s3_storages"."id", "scheduled_database_backup_executions"."s3_uploaded", "scheduled_database_backup_executions"."s3_storage_deleted", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_database_backup_executions" inner join "scheduled_database_backups" on "scheduled_database_backups"."id" = "scheduled_database_backup_executions"."scheduled_database_backup_id" left join "s3_storages" on "s3_storages"."id" = "scheduled_database_backups"."s3_storage_id" where "scheduled_database_backup_executions"."s3_uploaded" is not null;
insert into "volume_backup_s3_replicas" ("execution_id", "s3_storage_id", "s3_uploaded", "s3_storage_deleted", "created_at", "updated_at") select "id", "s3_storage_id", "s3_uploaded", "s3_storage_deleted", date_trunc('second', now()), date_trunc('second', now()) from "scheduled_volume_backup_executions" where "s3_storage_id" is not null;
