alter table "server_settings" add column "is_auto_security_updates_enabled" boolean not null default '0';
alter table "server_settings" add column "auto_security_updates_time" varchar(255) not null default '03:00';
