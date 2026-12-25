alter table "teams" add column "telegram_enabled" boolean not null default '0';
alter table "teams" add column "telegram_token" text null;
alter table "teams" add column "telegram_chat_id" text null;
alter table "teams" add column "telegram_notifications_test" boolean not null default '1';
alter table "teams" add column "telegram_notifications_deployments" boolean not null default '1';
alter table "teams" add column "telegram_notifications_status_changes" boolean not null default '1';
alter table "teams" add column "telegram_notifications_database_backups" boolean not null default '1';
