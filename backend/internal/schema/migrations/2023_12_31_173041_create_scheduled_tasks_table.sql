create table "scheduled_tasks" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "enabled" boolean not null default '1',
    "name" varchar(255) not null,
    "command" varchar(255) not null,
    "frequency" varchar(255) not null,
    "container" varchar(255) null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null,
    "application_id" bigint null,
    "service_id" bigint null,
    "team_id" bigint not null
);
alter table "scheduled_tasks" add constraint "scheduled_tasks_uuid_unique" unique ("uuid");
