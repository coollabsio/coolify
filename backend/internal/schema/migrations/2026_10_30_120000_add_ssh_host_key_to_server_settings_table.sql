alter table "server_settings" add column "ssh_host_key" text null;
alter table "server_settings" add column "ssh_host_key_source" varchar(255) null;
alter table "server_settings" add column "ssh_host_key_trusted_at" timestamp(0) without time zone null;
alter table "server_settings" add column "ssh_host_key_pending" text null;
alter table "server_settings" add column "is_ssh_host_key_check_disabled" boolean not null default '0';
