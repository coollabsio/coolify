alter table "email_notification_settings" add column if not exists "failure_count" integer not null default '0';
alter table "discord_notification_settings" add column if not exists "failure_count" integer not null default '0';
alter table "slack_notification_settings" add column if not exists "failure_count" integer not null default '0';
alter table "telegram_notification_settings" add column if not exists "failure_count" integer not null default '0';
alter table "pushover_notification_settings" add column if not exists "failure_count" integer not null default '0';
alter table "webhook_notification_settings" add column if not exists "failure_count" integer not null default '0';
