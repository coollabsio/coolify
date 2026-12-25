alter table "service_databases"
    alter column "service_id" type bigint,
    alter column "service_id" drop not null,
    alter column "service_id" drop default,
    alter column "service_id" drop identity if exists;
alter table "service_databases" add column "application_id" bigint null;
create index "service_databases_application_id_index" on "service_databases" ("application_id");
comment on column "service_databases"."service_id" is NULL;
