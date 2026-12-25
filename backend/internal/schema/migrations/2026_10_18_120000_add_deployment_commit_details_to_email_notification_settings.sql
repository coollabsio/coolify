alter table "email_notification_settings" add column if not exists "deployment_commit_details_email_notifications" boolean not null default '0';
