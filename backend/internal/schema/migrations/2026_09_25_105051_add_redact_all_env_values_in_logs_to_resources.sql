alter table "application_settings" add column "redact_all_env_values_in_logs" boolean not null default '1';
alter table "services" add column "redact_all_env_values_in_logs" boolean not null default '1';
