alter table "applications" add column if not exists "restart_count" integer not null default '0';
alter table "applications" add column if not exists "last_restart_at" timestamp(0) without time zone null;
alter table "applications" add column if not exists "last_restart_type" varchar(10) null;
