alter table "environment_variables" drop column "service_id";
alter table "environment_variables" drop column "database_id";
alter table "environment_variables" add column "standalone_postgresql_id" bigint null;
