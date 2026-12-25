alter table "instance_settings" add column "is_resale_license_active" boolean not null default '0';
alter table "instance_settings" add column "resale_license" text null;
