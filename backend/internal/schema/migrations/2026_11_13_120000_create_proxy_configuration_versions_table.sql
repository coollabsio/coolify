create table "proxy_configuration_versions" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "server_id" bigint not null,
    "configuration" text not null,
    "hash" varchar(255) not null,
    "source" varchar(255) not null,
    "user_id" bigint null,
    "applied_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "proxy_configuration_versions" add constraint "proxy_configuration_versions_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete cascade;
alter table "proxy_configuration_versions" add constraint "proxy_configuration_versions_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete set null;
create index "proxy_configuration_versions_server_id_created_at_index" on "proxy_configuration_versions" ("server_id", "created_at");
alter table "proxy_configuration_versions" add constraint "proxy_configuration_versions_uuid_unique" unique ("uuid");
