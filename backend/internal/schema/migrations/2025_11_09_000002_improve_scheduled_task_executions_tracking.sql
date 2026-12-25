alter table "scheduled_task_executions" add column if not exists "started_at" timestamp(0) without time zone null;
alter table "scheduled_task_executions" add column if not exists "retry_count" integer not null default '0';
alter table "scheduled_task_executions" add column if not exists "duration" decimal(10, 2) null;
comment on column "scheduled_task_executions"."duration" is 'Duration in seconds';
alter table "scheduled_task_executions" add column if not exists "error_details" text null;
