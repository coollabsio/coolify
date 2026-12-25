alter table "s3_storages" add column "type" varchar(255) not null default 's3';
alter table "s3_storages"
    alter column "bucket" type text,
    alter column "bucket" drop not null,
    alter column "bucket" drop default,
    alter column "bucket" drop identity if exists;
alter table "s3_storages" add column "private_key_id" bigint null;
alter table "s3_storages" add constraint "s3_storages_private_key_id_foreign" foreign key ("private_key_id") references "private_keys" ("id") on delete set null;
comment on column "s3_storages"."bucket" is NULL;
