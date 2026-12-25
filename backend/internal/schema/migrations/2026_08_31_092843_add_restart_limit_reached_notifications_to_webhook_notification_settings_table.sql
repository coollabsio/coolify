alter table "webhook_notification_settings" add column "restart_limit_reached_webhook_notifications" boolean not null default '1';
