alter table "applications" add column "restart_limit_reached" boolean not null default '0';
update "applications" set "restart_limit_reached" = true where "status"::text like 'exited%' and "restart_count" > 0 and "max_restart_count" > 0 and "restart_count" >= "max_restart_count" and "last_restart_type" = 'crash';
