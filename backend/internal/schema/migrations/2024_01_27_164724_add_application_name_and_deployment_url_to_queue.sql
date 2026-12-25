alter table "application_deployment_queues" add column "application_name" varchar(255) null;
alter table "application_deployment_queues" add column "server_name" varchar(255) null;
alter table "application_deployment_queues" add column "deployment_url" varchar(255) null;
