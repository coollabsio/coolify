alter table "server_settings" add column "is_logdrain_custom_enabled" boolean not null default '0';
alter table "server_settings" add column "logdrain_custom_config" text null;
alter table "server_settings" add column "logdrain_custom_config_parser" text null;
