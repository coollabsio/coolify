alter table "application_settings" add column "stop_grace_period" integer null;
comment on column "application_settings"."stop_grace_period" is 'Seconds to wait for graceful shutdown before forcing container stop (1-3600). Null uses default of 30 seconds.';
