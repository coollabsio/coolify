alter table "server_settings" add column "server_timezone" varchar(255) not null default '';
alter table "instance_settings" add column "instance_timezone" varchar(255) not null default 'UTC';
