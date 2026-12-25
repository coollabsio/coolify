create table "local_persistent_volumes" (
    "id" bigserial not null primary key,
    "name" varchar(255) not null,
    "mount_path" varchar(255) not null,
    "host_path" varchar(255) null,
    "container_id" varchar(255) null,
    "resource_type" varchar(255) null,
    "resource_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
create index "local_persistent_volumes_resource_type_resource_id_index" on "local_persistent_volumes" ("resource_type", "resource_id");
alter table "local_persistent_volumes" add constraint "local_persistent_volumes_name_resource_id_resource_type_unique" unique ("name", "resource_id", "resource_type");
