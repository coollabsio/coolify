alter table "standalone_clickhouses" add column "max_restart_count" integer not null default '10';
alter table "standalone_clickhouses" add column "restart_limit_reached" boolean not null default '0';
