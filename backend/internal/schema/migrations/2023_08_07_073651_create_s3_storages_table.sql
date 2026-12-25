create table "s3_storages" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "description" text null,
    "region" varchar(255) not null default 'us-east-1',
    "key" text not null,
    "secret" text not null,
    "bucket" text not null,
    "endpoint" text null,
    "team_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "s3_storages" add constraint "s3_storages_uuid_unique" unique ("uuid");
