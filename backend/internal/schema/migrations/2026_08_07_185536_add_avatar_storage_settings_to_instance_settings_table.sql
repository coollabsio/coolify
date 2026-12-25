alter table "instance_settings" add column "avatar_storage_type" varchar(255) not null default 'local';
alter table "instance_settings" add column "avatar_s3_storage_id" bigint null;
alter table "instance_settings" add constraint "instance_settings_avatar_s3_storage_id_foreign" foreign key ("avatar_s3_storage_id") references "s3_storages" ("id") on delete set null;
