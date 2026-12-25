alter table "local_file_volumes"
    alter column "mount_path" type text,
    alter column "mount_path" drop not null,
    alter column "mount_path" drop default,
    alter column "mount_path" drop identity if exists;
comment on column "local_file_volumes"."mount_path" is NULL;
-- go
