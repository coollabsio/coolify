alter table "local_persistent_volumes" add column if not exists "uuid" varchar(255) null;
update "local_persistent_volumes" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24) where "uuid" is null;
alter table "local_persistent_volumes"
    alter column "uuid" type varchar(255),
    alter column "uuid" set not null,
    alter column "uuid" drop default,
    alter column "uuid" drop identity if exists;
alter table "local_persistent_volumes" add constraint "local_persistent_volumes_uuid_unique" unique ("uuid");
comment on column "local_persistent_volumes"."uuid" is NULL;
