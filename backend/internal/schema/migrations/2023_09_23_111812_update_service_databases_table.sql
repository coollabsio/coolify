alter table "service_databases" add column "exclude_from_status" boolean not null default '0';
alter table "service_databases" add column "image" varchar(255) null;
