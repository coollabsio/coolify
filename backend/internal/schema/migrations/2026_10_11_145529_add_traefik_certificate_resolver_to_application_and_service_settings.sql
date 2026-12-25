alter table "application_settings" add column "traefik_certificate_resolver" varchar(255) null;
alter table "service_applications" add column "traefik_certificate_resolver" varchar(255) null;
