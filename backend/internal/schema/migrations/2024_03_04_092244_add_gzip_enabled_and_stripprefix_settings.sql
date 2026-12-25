alter table "application_settings" add column "is_gzip_enabled" boolean not null default '1';
alter table "application_settings" add column "is_stripprefix_enabled" boolean not null default '1';
alter table "service_applications" add column "is_stripprefix_enabled" boolean not null default '1';
alter table "service_databases" add column "is_gzip_enabled" boolean not null default '1';
alter table "service_databases" add column "is_stripprefix_enabled" boolean not null default '1';
