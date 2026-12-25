alter table "application_deployment_queues" add column "configuration_hash" varchar(255) null;
alter table "application_deployment_queues" add column "configuration_snapshot" json null;
alter table "application_deployment_queues" add column "configuration_diff" json null;
