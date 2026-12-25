alter table "instance_settings" add column "server_validation_rate_limit_seconds" integer not null default '600';
alter table "instance_settings" add column "server_validation_max_failures_per_ip" integer not null default '10';
alter table "instance_settings" add column "server_validation_max_failures_per_team" integer not null default '30';
