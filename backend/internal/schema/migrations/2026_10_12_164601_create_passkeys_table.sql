create table "passkeys" (
    "id" bigserial not null primary key,
    "user_id" bigint not null,
    "name" varchar(255) not null,
    "credential_id" varchar(255) not null,
    "credential" json not null,
    "last_used_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "passkeys" add constraint "passkeys_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade;
create index "passkeys_user_id_index" on "passkeys" ("user_id");
alter table "passkeys" add constraint "passkeys_credential_id_unique" unique ("credential_id");
alter table "instance_settings" add column "is_passkey_enabled" boolean not null default '1';
