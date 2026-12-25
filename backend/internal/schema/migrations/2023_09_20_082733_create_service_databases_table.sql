create table "service_databases" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "human_name" varchar(255) null,
    "description" text null,
    "ports" text null,
    "exposes" text null,
    "status" varchar(255) not null default 'exited',
    "service_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "service_databases" add constraint "service_databases_uuid_unique" unique ("uuid");
