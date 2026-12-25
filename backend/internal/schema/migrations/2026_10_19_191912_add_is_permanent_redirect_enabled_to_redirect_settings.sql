alter table "application_settings" add column "is_permanent_redirect_enabled" boolean not null default '0';
alter table "service_applications" add column "is_permanent_redirect_enabled" boolean not null default '0';
