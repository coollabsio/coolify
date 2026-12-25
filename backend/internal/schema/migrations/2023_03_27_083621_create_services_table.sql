create table "services" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "destination_type" varchar(255) not null,
    "destination_id" bigint not null,
    "environment_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
create index "services_destination_type_destination_id_index" on "services" ("destination_type", "destination_id");
alter table "services" add constraint "services_uuid_unique" unique ("uuid");
