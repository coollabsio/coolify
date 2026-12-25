alter table "scheduled_tasks" add column if not exists "timeout" integer not null default '300';
