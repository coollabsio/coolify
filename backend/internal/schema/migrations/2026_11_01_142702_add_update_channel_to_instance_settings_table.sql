alter table "instance_settings" add column "update_channel" varchar(255) not null default 'stable';
alter table "instance_settings" add column "update_custom_tag" varchar(255) null;
alter table "instance_settings" add column "previous_update_channel" varchar(255) null;
