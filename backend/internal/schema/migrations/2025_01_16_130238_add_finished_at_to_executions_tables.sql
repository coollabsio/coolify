alter table "application_deployment_queues" add column "finished_at" timestamp(0) without time zone null;
alter table "scheduled_database_backup_executions" add column "finished_at" timestamp(0) without time zone null;
alter table "scheduled_task_executions" add column "finished_at" timestamp(0) without time zone null;
