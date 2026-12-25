alter table "service_applications" add column "exclude_from_status" boolean not null default '0';
alter table "service_applications" add column "required_fqdn" boolean not null default '0';
alter table "service_applications" add column "image" varchar(255) null;
