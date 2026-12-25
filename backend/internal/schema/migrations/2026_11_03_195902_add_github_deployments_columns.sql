alter table "github_apps" add column "deployments" varchar(255) null;
alter table "application_deployment_queues" add column "github_deployment_id" bigint null;
alter table "application_deployment_queues" add column "github_deployment_state" varchar(255) null;
