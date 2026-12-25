alter table "scheduled_task_executions" add column "worker_host" varchar(255) null;
alter table "scheduled_database_backup_executions" add column "worker_host" varchar(255) null;
alter table "scheduled_volume_backup_executions" add column "worker_host" varchar(255) null;
