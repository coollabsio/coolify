alter table "email_notification_settings" add column if not exists "server_auto_update_email_notifications" boolean not null default '1';
alter table "discord_notification_settings" add column if not exists "server_auto_update_discord_notifications" boolean not null default '1';
alter table "slack_notification_settings" add column if not exists "server_auto_update_slack_notifications" boolean not null default '1';
alter table "telegram_notification_settings" add column if not exists "server_auto_update_telegram_notifications" boolean not null default '1';
alter table "pushover_notification_settings" add column if not exists "server_auto_update_pushover_notifications" boolean not null default '1';
alter table "webhook_notification_settings" add column if not exists "server_auto_update_webhook_notifications" boolean not null default '1';
alter table "telegram_notification_settings" add column if not exists "telegram_notifications_server_auto_update_thread_id" text null;
alter table "server_settings" add column if not exists "auto_security_updates_last_run" json null;
