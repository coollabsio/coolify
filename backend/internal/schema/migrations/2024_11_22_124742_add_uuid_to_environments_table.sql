alter table "environments" add column "uuid" varchar(255) null;
alter table "environments" add constraint "environments_uuid_unique" unique ("uuid");
update "environments" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24);
alter table "environments"
    alter column "uuid" type varchar(255),
    alter column "uuid" set not null,
    alter column "uuid" drop default,
    alter column "uuid" drop identity if exists;
comment on column "environments"."uuid" is NULL;
