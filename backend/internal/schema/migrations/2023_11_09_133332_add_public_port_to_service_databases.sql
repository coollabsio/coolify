alter table "service_databases" add column "public_port" integer null;
alter table "service_databases" add column "is_public" boolean not null default '0';
