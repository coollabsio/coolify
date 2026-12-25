alter table "applications" add column if not exists "health_check_type" text not null default 'http';
alter table "applications" add column if not exists "health_check_command" text null;
