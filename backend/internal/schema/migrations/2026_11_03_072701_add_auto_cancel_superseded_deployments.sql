alter table "application_settings" add column if not exists "is_auto_cancel_queued_deployments_enabled" boolean not null default '1';
alter table "application_settings" add column if not exists "is_auto_cancel_building_deployments_enabled" boolean not null default '0';
alter table "application_deployment_queues" add column if not exists "deploy_started_at" timestamp(0) without time zone null;
