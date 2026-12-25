alter table "slack_notification_settings" add column "restart_limit_reached_slack_notifications" boolean not null default '1';
