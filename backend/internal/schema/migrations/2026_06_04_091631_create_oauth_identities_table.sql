create table "oauth_identities" (
    "id" bigserial not null primary key,
    "user_id" bigint not null,
    "provider" varchar(255) not null,
    "issuer" varchar(255) not null,
    "provider_user_id" varchar(255) not null,
    "email" varchar(255) null,
    "raw_claims" json null,
    "last_login_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "oauth_identities" add constraint "oauth_identities_user_id_foreign" foreign key ("user_id") references "users" ("id") on delete cascade;
alter table "oauth_identities" add constraint "oauth_identity_provider_issuer_user_unique" unique ("provider", "issuer", "provider_user_id");
create index "oauth_identities_email_index" on "oauth_identities" ("email");
