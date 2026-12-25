-- unless column cloud_provider_tokens.uuid
alter table "cloud_provider_tokens" add column if not exists "uuid" varchar(255) null;
alter table "cloud_provider_tokens" add constraint "cloud_provider_tokens_uuid_unique" unique ("uuid");
update "cloud_provider_tokens" set "uuid" = substr(md5(gen_random_uuid()::text), 1, 24);
alter table "cloud_provider_tokens"
    alter column "uuid" type varchar(255),
    alter column "uuid" set not null,
    alter column "uuid" drop default,
    alter column "uuid" drop identity if exists;
comment on column "cloud_provider_tokens"."uuid" is NULL;
-- end
