alter table "environment_variables" add column if not exists "uses_legacy_escaping" boolean not null default '1';
alter table "environment_variables"
    alter column "uses_legacy_escaping" type boolean,
    alter column "uses_legacy_escaping" set not null,
    alter column "uses_legacy_escaping" set default '0',
    alter column "uses_legacy_escaping" drop identity if exists;
comment on column "environment_variables"."uses_legacy_escaping" is NULL;
