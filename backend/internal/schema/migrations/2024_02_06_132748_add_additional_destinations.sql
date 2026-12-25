create table "additional_destinations" (
    "id" bigserial not null primary key,
    "application_id" bigint not null,
    "server_id" bigint not null,
    "status" varchar(255) not null default 'exited',
    "standalone_docker_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "additional_destinations" add constraint "additional_destinations_application_id_foreign" foreign key ("application_id") references "applications" ("id") on delete cascade;
alter table "additional_destinations" add constraint "additional_destinations_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete cascade;
alter table "additional_destinations" add constraint "additional_destinations_standalone_docker_id_foreign" foreign key ("standalone_docker_id") references "standalone_dockers" ("id") on delete cascade;
alter table "applications" drop column "additional_destinations";
