alter table "scheduled_database_backups" add column "databases_to_backup" text null;
alter table "scheduled_database_backup_executions" add column "database_name" varchar(255) null;
