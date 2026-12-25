alter table "application_settings" add column "is_include_timestamps" boolean not null default '0';
alter table "service_applications" add column "is_include_timestamps" boolean not null default '0';
alter table "service_databases" add column "is_include_timestamps" boolean not null default '0';
alter table "standalone_mysqls" add column "is_include_timestamps" boolean not null default '0';
alter table "standalone_postgresqls" add column "is_include_timestamps" boolean not null default '0';
alter table "standalone_redis" add column "is_include_timestamps" boolean not null default '0';
alter table "standalone_mongodbs" add column "is_include_timestamps" boolean not null default '0';
