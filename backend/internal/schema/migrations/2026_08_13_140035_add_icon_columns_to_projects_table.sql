alter table "projects" add column "icon_path" varchar(255) null;
alter table "projects" add column "icon_storage_type" varchar(255) null;
alter table "projects" add column "icon_s3_storage_id" bigint null;
alter table "projects" add constraint "projects_icon_s3_storage_id_foreign" foreign key ("icon_s3_storage_id") references "s3_storages" ("id") on delete set null;
