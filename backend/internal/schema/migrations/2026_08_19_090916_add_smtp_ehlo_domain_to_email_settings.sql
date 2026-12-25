alter table "instance_settings" add column "smtp_ehlo_domain" varchar(255) null;
alter table "email_notification_settings" add column "smtp_ehlo_domain" varchar(255) null;
