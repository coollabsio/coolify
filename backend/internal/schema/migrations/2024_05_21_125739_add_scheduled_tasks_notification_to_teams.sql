alter table "teams" add column "telegram_notifications_scheduled_tasks" boolean not null default '1';
alter table "teams" add column "smtp_notifications_scheduled_tasks" boolean not null default '0';
alter table "teams" add column "discord_notifications_scheduled_tasks" boolean not null default '1';
alter table "teams" add column "telegram_notifications_scheduled_tasks_thread_id" text null;
