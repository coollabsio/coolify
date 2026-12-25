alter table "teams" add column "resend_enabled" boolean not null default '0';
alter table "teams" add column "resend_api_key" text null;
alter table "teams" add column "use_instance_email_settings" boolean not null default '0';
