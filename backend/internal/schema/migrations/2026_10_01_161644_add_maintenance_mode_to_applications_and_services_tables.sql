alter table "applications" add column "is_maintenance_enabled" boolean not null default '0';
alter table "applications" add column "maintenance_page" text null;
alter table "services" add column "is_maintenance_enabled" boolean not null default '0';
alter table "services" add column "maintenance_page" text null;
