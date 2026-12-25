alter table "cloud_init_scripts" add column "uuid" varchar(255) null;
alter table "cloud_init_scripts" add constraint "cloud_init_scripts_uuid_unique" unique ("uuid");
update "cloud_init_scripts" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24);
