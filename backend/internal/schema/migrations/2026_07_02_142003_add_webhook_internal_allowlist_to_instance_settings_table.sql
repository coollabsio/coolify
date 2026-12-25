alter table "instance_settings" add column "webhook_allowed_internal_hosts" json null;
alter table "instance_settings" add column "webhook_allow_localhost" boolean not null default '0';
