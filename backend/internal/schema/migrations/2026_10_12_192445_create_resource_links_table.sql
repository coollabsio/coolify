create table "resource_links" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "environment_id" bigint not null,
    "source_type" varchar(255) not null,
    "source_id" bigint not null,
    "target_type" varchar(255) not null,
    "target_id" bigint not null,
    "label" varchar(64) null,
    "created_by" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "resource_links" add constraint "resource_links_environment_id_foreign" foreign key ("environment_id") references "environments" ("id") on delete cascade;
create index "resource_links_source_type_source_id_index" on "resource_links" ("source_type", "source_id");
create index "resource_links_target_type_target_id_index" on "resource_links" ("target_type", "target_id");
alter table "resource_links" add constraint "resource_links_created_by_foreign" foreign key ("created_by") references "users" ("id") on delete set null;
alter table "resource_links" add constraint "resource_links_unique_direction" unique ("environment_id", "source_type", "source_id", "target_type", "target_id");
alter table "resource_links" add constraint "resource_links_uuid_unique" unique ("uuid");
