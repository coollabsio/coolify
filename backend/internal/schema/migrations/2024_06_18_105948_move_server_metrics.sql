alter table "servers" drop column "is_metrics_enabled";
alter table "server_settings" add column "is_metrics_enabled" boolean not null default '0';
alter table "server_settings" add column "metrics_refresh_rate_seconds" integer not null default '5';
alter table "server_settings" add column "metrics_history_days" integer not null default '30';
alter table "server_settings" add column "metrics_token" varchar(255) null;
