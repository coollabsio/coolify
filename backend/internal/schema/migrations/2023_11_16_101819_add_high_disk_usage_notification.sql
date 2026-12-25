alter table "servers" add column "high_disk_usage_notification_sent" boolean not null default '0';
alter table "servers" rename column "unreachable_email_sent" to "unreachable_notification_sent";
