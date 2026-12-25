alter table "scheduled_tasks" add column if not exists "consecutive_failures" integer not null default '0';
alter table "scheduled_tasks" add column if not exists "failing_since" timestamp(0) without time zone null;
alter table "scheduled_tasks" add column if not exists "disabled_reason" text null;
ALTER TABLE scheduled_task_executions DROP CONSTRAINT IF EXISTS scheduled_task_executions_status_check;
ALTER TABLE scheduled_task_executions ADD CONSTRAINT scheduled_task_executions_status_check CHECK (status IN ('success', 'failed', 'running', 'skipped'));
