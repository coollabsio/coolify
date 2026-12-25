create table "github_runner_executions" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "github_app_id" bigint not null,
    "github_runner_config_id" bigint null,
    "server_id" bigint null,
    "status" varchar(255) not null default 'queued',
    "trigger_workflow_job_id" bigint not null,
    "workflow_job_id" bigint null,
    "workflow_job_html_url" varchar(255) null,
    "workflow_name" varchar(255) null,
    "job_name" varchar(255) null,
    "repository_full_name" varchar(255) null,
    "labels" json null,
    "runner_name" varchar(255) null,
    "runner_id" bigint null,
    "conclusion" varchar(255) null,
    "error_message" text null,
    "provision_attempts" smallint not null default '0',
    "queued_at" timestamp(0) without time zone null,
    "ready_at" timestamp(0) without time zone null,
    "started_at" timestamp(0) without time zone null,
    "completed_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "github_runner_executions" add constraint "github_runner_executions_github_app_id_foreign" foreign key ("github_app_id") references "github_apps" ("id") on delete cascade;
alter table "github_runner_executions" add constraint "github_runner_executions_github_runner_config_id_foreign" foreign key ("github_runner_config_id") references "github_runner_configs" ("id") on delete set null;
alter table "github_runner_executions" add constraint "github_runner_executions_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete set null;
alter table "github_runner_executions" add constraint "github_runner_executions_github_app_id_trigger_workflow_job_id_unique" unique ("github_app_id", "trigger_workflow_job_id");
create index "github_runner_executions_github_app_id_runner_name_index" on "github_runner_executions" ("github_app_id", "runner_name");
create index "github_runner_executions_github_app_id_status_index" on "github_runner_executions" ("github_app_id", "status");
create index "github_runner_executions_github_runner_config_id_status_index" on "github_runner_executions" ("github_runner_config_id", "status");
alter table "github_runner_executions" add constraint "github_runner_executions_uuid_unique" unique ("uuid");
