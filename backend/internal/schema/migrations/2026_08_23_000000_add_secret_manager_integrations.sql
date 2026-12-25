alter table "integration_tokens" add column "metadata" json null;
create table "secret_manager_links" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "resourceable_type" varchar(255) not null,
    "resourceable_id" bigint not null,
    "integration_token_id" bigint not null,
    "settings" json null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "secret_manager_links" add constraint "secret_manager_links_integration_token_id_foreign" foreign key ("integration_token_id") references "integration_tokens" ("id") on delete cascade;
alter table "secret_manager_links" add constraint "secret_manager_links_resourceable_type_resourceable_id_unique" unique ("resourceable_type", "resourceable_id");
alter table "secret_manager_links" add constraint "secret_manager_links_uuid_unique" unique ("uuid");
