alter table "server_settings" add column "delete_unused_volumes" boolean not null default '0';
alter table "server_settings" add column "delete_unused_networks" boolean not null default '0';
