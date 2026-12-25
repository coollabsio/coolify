create table "local_file_volumes" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "fs_path" text not null,
    "mount_path" varchar(255) not null,
    "content" text null,
    "resource_type" varchar(255) null,
    "resource_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
create index "local_file_volumes_resource_type_resource_id_index" on "local_file_volumes" ("resource_type", "resource_id");
alter table "local_file_volumes" add constraint "local_file_volumes_mount_path_resource_id_resource_type_unique" unique ("mount_path", "resource_id", "resource_type");
