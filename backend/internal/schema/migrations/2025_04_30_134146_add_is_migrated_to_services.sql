alter table "service_applications" add column "is_migrated" boolean not null default '0';
alter table "service_databases" add column "is_migrated" boolean not null default '0';
alter table "service_databases" add column "custom_type" varchar(255) null;
