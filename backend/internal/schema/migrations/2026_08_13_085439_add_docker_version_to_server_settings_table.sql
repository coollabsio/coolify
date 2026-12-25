alter table "server_settings" add column "docker_version" varchar(255) null;
alter table "server_settings" add column "docker_version_checked_at" timestamp(0) without time zone null;
alter table "server_settings" add column "compose_version" varchar(255) null;
alter table "server_settings" add column "compose_version_checked_at" timestamp(0) without time zone null;
