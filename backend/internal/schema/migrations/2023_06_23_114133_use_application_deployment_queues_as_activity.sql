alter table "application_deployment_queues" add column "logs" text null;
alter table "application_deployment_queues" add column "current_process_id" varchar(255) null;
