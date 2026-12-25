alter table "email_notification_settings" add column if not exists "traefik_outdated_email_notifications" boolean not null default '1';
