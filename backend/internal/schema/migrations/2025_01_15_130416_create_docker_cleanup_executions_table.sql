create table "docker_cleanup_executions" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "status" varchar(255) check ("status" in ('success', 'failed', 'running')) not null default 'running',
    "message" text null,
    "cleanup_log" json null,
    "server_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null,
    "finished_at" timestamp(0) without time zone null
);
alter table "docker_cleanup_executions" add constraint "docker_cleanup_executions_uuid_unique" unique ("uuid");
