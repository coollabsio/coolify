alter table "standalone_keydbs" add column "max_restart_count" integer not null default '10';
alter table "standalone_keydbs" add column "restart_limit_reached" boolean not null default '0';
