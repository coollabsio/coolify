alter table "shared_environment_variables"
    alter column "value" type text,
    alter column "value" set not null,
    alter column "value" drop default,
    alter column "value" drop identity if exists;
comment on column "shared_environment_variables"."value" is NULL;
