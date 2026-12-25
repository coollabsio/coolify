alter table "instance_settings" add column "is_api_enabled" boolean not null default '1';
alter table "instance_settings" add column "allowed_ips" text null;
