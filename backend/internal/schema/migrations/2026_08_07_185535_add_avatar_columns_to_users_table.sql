alter table "users" add column "avatar_path" varchar(255) null;
alter table "users" add column "avatar_storage_type" varchar(255) null;
alter table "users" add column "avatar_s3_storage_id" bigint null;
alter table "users" add constraint "users_avatar_s3_storage_id_foreign" foreign key ("avatar_s3_storage_id") references "s3_storages" ("id") on delete set null;
