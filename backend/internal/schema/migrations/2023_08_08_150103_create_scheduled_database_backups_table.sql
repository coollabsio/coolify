create table "scheduled_database_backups" (
    "id" bigserial not null primary key,
    "description" text null,
    "uuid" varchar(255) not null,
    "enabled" boolean not null default '1',
    "save_s3" boolean not null default '1',
    "frequency" varchar(255) not null,
    "number_of_backups_locally" integer not null default '7',
    "database_type" varchar(255) not null,
    "database_id" bigint not null,
    "s3_storage_id" bigint null,
    "team_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
create index "scheduled_database_backups_database_type_database_id_index" on "scheduled_database_backups" ("database_type", "database_id");
alter table "scheduled_database_backups" add constraint "scheduled_database_backups_uuid_unique" unique ("uuid");
