-- unless table cloud_provider_tokens
create table if not exists "cloud_provider_tokens" (
    "id" bigserial not null primary key,
    "team_id" bigint not null,
    "provider" varchar(255) not null,
    "token" text not null,
    "name" varchar(255) null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "cloud_provider_tokens" add constraint "cloud_provider_tokens_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
create index if not exists "cloud_provider_tokens_team_id_provider_index" on "cloud_provider_tokens" ("team_id", "provider");
-- end
