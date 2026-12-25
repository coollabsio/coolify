alter table "instance_settings" add column if not exists "smtp_server_name" varchar(255) null;
alter table "instance_settings" add column if not exists "smtp_servers" text null;
alter table "email_notification_settings" add column if not exists "smtp_server_name" varchar(255) null;
alter table "email_notification_settings" add column if not exists "smtp_servers" text null;
