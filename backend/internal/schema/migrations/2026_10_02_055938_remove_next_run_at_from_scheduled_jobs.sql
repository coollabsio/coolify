-- if column scheduled_database_backups.next_run_at
drop index "scheduled_database_backups_enabled_next_run_at_index";
alter table "scheduled_database_backups" drop column "next_run_at";
-- end
-- if column scheduled_tasks.next_run_at
drop index "scheduled_tasks_enabled_next_run_at_index";
alter table "scheduled_tasks" drop column "next_run_at";
-- end
-- if column scheduled_volume_backups.next_run_at
drop index "scheduled_volume_backups_enabled_next_run_at_index";
alter table "scheduled_volume_backups" drop column "next_run_at";
-- end
-- if column server_settings.docker_cleanup_next_run_at
drop index "server_settings_docker_cleanup_next_run_at_index";
alter table "server_settings" drop column "docker_cleanup_next_run_at";
-- end
-- unless table scheduled_job_states
create table "scheduled_job_states" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "schedule_key" varchar(255) not null,
    "last_scheduled_for" timestamp(0) with time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "scheduled_job_states" add constraint "scheduled_job_states_uuid_unique" unique ("uuid");
alter table "scheduled_job_states" add constraint "scheduled_job_states_schedule_key_unique" unique ("schedule_key");
-- end
