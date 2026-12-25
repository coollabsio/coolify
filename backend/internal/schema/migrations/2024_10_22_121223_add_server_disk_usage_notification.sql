alter table "teams" add column "discord_notifications_server_disk_usage" boolean not null default '1';
alter table "teams" add column "smtp_notifications_server_disk_usage" boolean not null default '1';
alter table "teams" add column "telegram_notifications_server_disk_usage" boolean not null default '1';
