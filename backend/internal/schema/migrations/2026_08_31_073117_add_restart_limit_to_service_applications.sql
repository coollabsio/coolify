alter table "service_applications" add column "restart_count" integer not null default '0';
alter table "service_applications" add column "max_restart_count" integer not null default '10';
alter table "service_applications" add column "restart_limit_reached" boolean not null default '0';
alter table "service_applications" add column "last_restart_at" timestamp(0) without time zone null;
alter table "service_applications" add column "last_restart_type" varchar(10) null;
