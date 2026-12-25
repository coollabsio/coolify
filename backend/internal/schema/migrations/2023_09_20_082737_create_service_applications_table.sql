create table "service_applications" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "human_name" varchar(255) null,
    "description" text null,
    "fqdn" varchar(255) null,
    "ports" text null,
    "exposes" text null,
    "status" varchar(255) not null default 'exited',
    "service_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "service_applications" add constraint "service_applications_uuid_unique" unique ("uuid");
alter table "service_applications" add constraint "service_applications_fqdn_unique" unique ("fqdn");
