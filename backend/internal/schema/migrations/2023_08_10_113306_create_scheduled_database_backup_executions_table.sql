create table "scheduled_database_backup_executions" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "status" varchar(255) check ("status" in ('success', 'failed', 'running')) not null default 'running',
    "message" text null,
    "size" text null,
    "filename" text null,
    "scheduled_database_backup_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_database_backup_executions" add constraint "scheduled_database_backup_executions_uuid_unique" unique ("uuid");
