alter table "teams" add column "smtp_notifications_database_backups" boolean not null default '1';
alter table "teams" add column "discord_notifications_database_backups" boolean not null default '1';
