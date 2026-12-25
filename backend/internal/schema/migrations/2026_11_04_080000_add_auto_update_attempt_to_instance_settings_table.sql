alter table "instance_settings" add column "auto_update_target_version" varchar(255) null;
alter table "instance_settings" add column "auto_update_started_at" timestamp(0) without time zone null;
