alter table "instance_settings" add column "auto_update_frequency" varchar(255) not null default '0 0 * * *';
alter table "instance_settings" add column "update_check_frequency" varchar(255) not null default '0 * * * *';
alter table "instance_settings" add column "new_version_available" boolean not null default '0';
