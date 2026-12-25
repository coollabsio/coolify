alter table "telegram_notification_settings" add column "restart_limit_reached_telegram_notifications" boolean not null default '1';
alter table "telegram_notification_settings" add column "telegram_notifications_restart_limit_reached_thread_id" text null;
