alter table "local_file_volumes" add column "fs_path_hash" varchar(64) null;
update "local_file_volumes" set "fs_path_hash" = encode(sha256(convert_to(coalesce("fs_path", ''), 'UTF8')), 'hex');
alter table "local_file_volumes"
    alter column "fs_path_hash" type varchar(64),
    alter column "fs_path_hash" set not null,
    alter column "fs_path_hash" drop default,
    alter column "fs_path_hash" drop identity if exists;
alter table "local_file_volumes" drop constraint "local_file_volumes_mount_path_resource_id_resource_type_unique";
alter table "local_file_volumes" add constraint "local_file_volumes_source_mount_resource_unique" unique ("fs_path_hash", "mount_path", "resource_id", "resource_type");
comment on column "local_file_volumes"."fs_path_hash" is NULL;
