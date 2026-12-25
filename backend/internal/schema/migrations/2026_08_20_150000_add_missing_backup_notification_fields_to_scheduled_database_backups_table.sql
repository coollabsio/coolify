alter table "scheduled_database_backups" add column "missing_backup_notification_days" integer not null default '0';
alter table "scheduled_database_backups" add column "missing_backup_notification_sent_at" timestamp(0) without time zone null;
alter table "scheduled_database_backups" add column "last_execution_at" timestamp(0) without time zone null;
