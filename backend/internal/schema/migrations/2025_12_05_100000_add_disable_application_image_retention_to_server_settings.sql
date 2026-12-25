alter table "server_settings" add column if not exists "disable_application_image_retention" boolean not null default '0';
