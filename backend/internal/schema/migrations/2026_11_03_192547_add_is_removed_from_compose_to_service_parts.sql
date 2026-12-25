alter table "service_applications" add column "is_removed_from_compose" boolean not null default '0';
alter table "service_databases" add column "is_removed_from_compose" boolean not null default '0';
