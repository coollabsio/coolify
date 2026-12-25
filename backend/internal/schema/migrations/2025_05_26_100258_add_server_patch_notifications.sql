alter table "email_notification_settings" add column "server_patch_email_notifications" boolean not null default '1';
alter table "discord_notification_settings" add column "server_patch_discord_notifications" boolean not null default '1';
alter table "telegram_notification_settings" add column "server_patch_telegram_notifications" boolean not null default '1';
alter table "telegram_notification_settings" add column "telegram_notifications_server_patch_thread_id" varchar(255) null;
alter table "slack_notification_settings" add column "server_patch_slack_notifications" boolean not null default '1';
alter table "pushover_notification_settings" add column "server_patch_pushover_notifications" boolean not null default '1';
