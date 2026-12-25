update "application_deployment_queues" set "finished_at" = updated_at where "finished_at" is null;
update "scheduled_database_backup_executions" set "finished_at" = updated_at where "finished_at" is null;
update "scheduled_task_executions" set "finished_at" = updated_at where "finished_at" is null;
