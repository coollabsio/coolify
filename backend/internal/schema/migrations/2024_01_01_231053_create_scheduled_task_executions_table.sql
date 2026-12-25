create table "scheduled_task_executions" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "status" varchar(255) check ("status" in ('success', 'failed', 'running')) not null default 'running',
    "message" text null,
    "scheduled_task_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_task_executions" add constraint "scheduled_task_executions_uuid_unique" unique ("uuid");
