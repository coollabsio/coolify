create table "standalone_dockers" (
    "id" bigserial not null primary key,
    "name" varchar(255) not null,
    "uuid" varchar(255) not null,
    "network" varchar(255) not null,
    "server_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "standalone_dockers" add constraint "standalone_dockers_server_id_network_unique" unique ("server_id", "network");
alter table "standalone_dockers" add constraint "standalone_dockers_uuid_unique" unique ("uuid");
