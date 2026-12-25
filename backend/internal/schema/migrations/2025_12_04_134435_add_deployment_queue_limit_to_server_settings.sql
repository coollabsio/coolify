alter table "server_settings" add column if not exists "deployment_queue_limit" integer not null default '25';
