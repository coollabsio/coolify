-- unless column instance_settings.resend_from_address
alter table "instance_settings" add column if not exists "resend_from_address" text null;
alter table "instance_settings" add column if not exists "resend_from_name" text null;
update "instance_settings" set "resend_from_address" = smtp_from_address, "resend_from_name" = smtp_from_name;
-- end
-- unless column email_notification_settings.resend_from_address
alter table "email_notification_settings" add column if not exists "resend_from_address" text null;
alter table "email_notification_settings" add column if not exists "resend_from_name" text null;
update "email_notification_settings" set "resend_from_address" = smtp_from_address, "resend_from_name" = smtp_from_name;
-- end
