alter table "application_settings" add column "is_container_label_escape_enabled" boolean not null default '1';
alter table "services" add column "is_container_label_escape_enabled" boolean not null default '1';
