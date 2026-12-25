alter table "application_deployment_queues" add column if not exists "is_mcp" boolean not null default '0';
