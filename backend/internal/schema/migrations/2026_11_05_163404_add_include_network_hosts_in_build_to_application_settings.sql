alter table "application_settings" add column if not exists "include_network_hosts_in_build" boolean not null default '1';
