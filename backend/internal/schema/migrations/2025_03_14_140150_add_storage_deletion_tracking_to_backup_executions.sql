alter table "scheduled_database_backup_executions" add column "local_storage_deleted" boolean not null default '0';
alter table "scheduled_database_backup_executions" add column "s3_storage_deleted" boolean not null default '0';
