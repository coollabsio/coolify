alter table "application_settings" add column if not exists "docker_images_to_keep" integer not null default '2';
