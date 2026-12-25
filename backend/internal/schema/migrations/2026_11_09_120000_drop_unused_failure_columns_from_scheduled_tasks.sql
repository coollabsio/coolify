alter table "scheduled_tasks" drop column if exists "failure_count";
alter table "scheduled_tasks" drop column if exists "auto_disabled_at";
