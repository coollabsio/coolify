alter table "server_settings" add column "patch_check_frequency" varchar(255) null;
alter table "server_settings" add column "patch_check_result" json null;
alter table "server_settings" add column "patch_check_error" text null;
alter table "server_settings" add column "patch_checked_at" timestamp(0) without time zone null;
