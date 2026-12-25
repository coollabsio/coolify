alter table "instance_settings" add column "is_dns_validation_enabled" boolean not null default '1';
alter table "instance_settings" add column "custom_dns_servers" varchar(255) null default '1.1.1.1';
