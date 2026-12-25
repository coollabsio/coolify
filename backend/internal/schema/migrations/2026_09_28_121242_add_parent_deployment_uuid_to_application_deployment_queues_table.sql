alter table "application_deployment_queues" add column "parent_deployment_uuid" varchar(255) null;
create index "application_deployment_queues_parent_deployment_uuid_index" on "application_deployment_queues" ("parent_deployment_uuid");
