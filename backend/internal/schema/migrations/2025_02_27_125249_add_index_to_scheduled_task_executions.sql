create index "scheduled_task_executions_task_id_created_at_index" on "scheduled_task_executions" ("scheduled_task_id", "created_at");
create index "scheduled_db_backup_executions_backup_id_created_at_index" on "scheduled_database_backup_executions" ("scheduled_database_backup_id", "created_at");
