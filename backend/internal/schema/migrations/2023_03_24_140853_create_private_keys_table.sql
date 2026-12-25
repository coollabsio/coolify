create table "private_keys" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "description" varchar(255) null,
    "private_key" text not null,
    "is_git_related" boolean not null default '0',
    "team_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "private_keys" add constraint "private_keys_uuid_unique" unique ("uuid");
