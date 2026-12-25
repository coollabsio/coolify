alter table "scheduled_volume_backup_executions" add column "recovery_last_attempt_at" timestamp(0) with time zone null;
alter table "scheduled_volume_backup_executions" add column "recovery_error" varchar(32) null;
alter table "scheduled_volume_backup_executions" add column "recovery_needs_attention" boolean not null default '0';
create index "scheduled_volume_executions_recovery_index" on "scheduled_volume_backup_executions" ("stop_recovery_pending", "s3_cleanup_pending", "recovery_needs_attention");
