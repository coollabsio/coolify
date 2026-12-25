alter table "application_settings" add column "rolling_update_drain_seconds" integer not null default '5';
comment on column "application_settings"."rolling_update_drain_seconds" is 'Seconds to wait after the new container is healthy before old containers stop during a rolling update (0-300). 0 turns the wait off.';
