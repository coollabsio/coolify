alter table "instance_settings" add column "file_download_s3_storage_id" bigint null;
alter table "instance_settings" add constraint "instance_settings_file_download_s3_storage_id_foreign" foreign key ("file_download_s3_storage_id") references "s3_storages" ("id") on delete set null;
