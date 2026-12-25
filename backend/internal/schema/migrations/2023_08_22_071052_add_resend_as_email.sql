alter table "instance_settings" add column "resend_enabled" boolean not null default '0';
alter table "instance_settings" add column "resend_api_key" text null;
