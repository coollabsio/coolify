alter table "environment_variables"
    alter column "value" type text,
    alter column "value" drop not null,
    alter column "value" drop default,
    alter column "value" drop identity if exists;
comment on column "environment_variables"."value" is NULL;
