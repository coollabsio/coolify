alter table "teams" add column "smtp_enabled" boolean not null default '0';
alter table "teams" add column "smtp_from_address" varchar(255) null;
alter table "teams" add column "smtp_from_name" varchar(255) null;
alter table "teams" add column "smtp_recipients" varchar(255) null;
alter table "teams" add column "smtp_host" varchar(255) null;
alter table "teams" add column "smtp_port" integer null;
alter table "teams" add column "smtp_encryption" varchar(255) null;
alter table "teams" add column "smtp_username" text null;
alter table "teams" add column "smtp_password" text null;
alter table "teams" add column "smtp_timeout" integer null;
alter table "teams" add column "smtp_notifications_test" boolean not null default '1';
alter table "teams" add column "smtp_notifications_deployments" boolean not null default '0';
alter table "teams" add column "smtp_notifications_status_changes" boolean not null default '0';
alter table "teams" add column "discord_enabled" boolean not null default '0';
alter table "teams" add column "discord_webhook_url" varchar(255) null;
alter table "teams" add column "discord_notifications_test" boolean not null default '1';
alter table "teams" add column "discord_notifications_deployments" boolean not null default '1';
alter table "teams" add column "discord_notifications_status_changes" boolean not null default '1';
-- The PHP file no longer reads these JSON columns: with the models of today, it resets the settings to their defaults.
update "teams" set
    "smtp_enabled" = coalesce((smtp->>'enabled')::boolean, false),
    "smtp_from_address" = smtp->>'from_address',
    "smtp_from_name" = smtp->>'from_name',
    "smtp_recipients" = smtp->>'recipients',
    "smtp_host" = smtp->>'host',
    "smtp_port" = (smtp->>'port')::integer,
    "smtp_encryption" = smtp->>'encryption',
    "smtp_username" = smtp->>'username',
    "smtp_password" = smtp->>'password',
    "smtp_timeout" = (smtp->>'timeout')::integer,
    "smtp_notifications_test" = coalesce((smtp_notifications->>'test')::boolean, true),
    "smtp_notifications_deployments" = coalesce((smtp_notifications->>'deployments')::boolean, false),
    "smtp_notifications_status_changes" = coalesce((smtp_notifications->>'status_changes')::boolean, false),
    "discord_enabled" = coalesce((discord->>'enabled')::boolean, false),
    "discord_webhook_url" = discord->>'webhook_url',
    "discord_notifications_test" = coalesce((discord_notifications->>'test')::boolean, true),
    "discord_notifications_deployments" = coalesce((discord_notifications->>'deployments')::boolean, true),
    "discord_notifications_status_changes" = coalesce((discord_notifications->>'status_changes')::boolean, true);
alter table "teams" drop column "smtp";
alter table "teams" drop column "smtp_notifications";
alter table "teams" drop column "discord";
alter table "teams" drop column "discord_notifications";
alter table "instance_settings" add column "smtp_enabled" boolean not null default '0';
alter table "instance_settings" add column "smtp_from_address" varchar(255) null;
alter table "instance_settings" add column "smtp_from_name" varchar(255) null;
alter table "instance_settings" add column "smtp_recipients" text null;
alter table "instance_settings" add column "smtp_host" varchar(255) null;
alter table "instance_settings" add column "smtp_port" integer null;
alter table "instance_settings" add column "smtp_encryption" varchar(255) null;
alter table "instance_settings" add column "smtp_username" text null;
alter table "instance_settings" add column "smtp_password" text null;
alter table "instance_settings" add column "smtp_timeout" integer null;
update "instance_settings" set
    "smtp_enabled" = coalesce((smtp->>'enabled')::boolean, false),
    "smtp_from_address" = smtp->>'from_address',
    "smtp_from_name" = smtp->>'from_name',
    "smtp_recipients" = smtp->>'recipients',
    "smtp_host" = smtp->>'host',
    "smtp_port" = (smtp->>'port')::integer,
    "smtp_encryption" = smtp->>'encryption',
    "smtp_username" = smtp->>'username',
    "smtp_password" = smtp->>'password',
    "smtp_timeout" = (smtp->>'timeout')::integer;
-- go
alter table "instance_settings" drop column "smtp";
