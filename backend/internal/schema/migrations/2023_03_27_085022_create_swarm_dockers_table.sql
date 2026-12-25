create table "swarm_dockers" (
    "id" bigserial not null primary key,
    "name" varchar(255) not null,
    "uuid" varchar(255) not null,
    "server_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "swarm_dockers" add constraint "swarm_dockers_uuid_unique" unique ("uuid");
