create table "trusted_publishers" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "user_id" bigint not null,
    "team_id" bigint not null,
    "name" varchar(255) not null,
    "issuer" varchar(255) not null,
    "audience" varchar(255) not null,
    "subject" varchar(255) not null,
    "claims" json null,
    "abilities" json not null,
    "scopes" json null,
    "token_ttl_minutes" smallint not null default '15',
    "last_used_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "trusted_publishers" add constraint "trusted_publishers_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade;
alter table "trusted_publishers" add constraint "trusted_publishers_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
create index "trusted_publishers_issuer_index" on "trusted_publishers" ("issuer");
alter table "trusted_publishers" add constraint "trusted_publishers_uuid_unique" unique ("uuid");
alter table "personal_access_tokens" add column "trusted_publisher_id" bigint null;
alter table "personal_access_tokens" add constraint "personal_access_tokens_trusted_publisher_id_foreign" foreign key ("trusted_publisher_id") references "trusted_publishers" ("id") on delete cascade;
create table "trusted_publisher_redemptions" (
    "id" bigserial not null primary key,
    "token_hash" varchar(64) not null,
    "expires_at" timestamp(0) without time zone not null
);
alter table "trusted_publisher_redemptions" add constraint "trusted_publisher_redemptions_token_hash_unique" unique ("token_hash");
create index "trusted_publisher_redemptions_expires_at_index" on "trusted_publisher_redemptions" ("expires_at");
