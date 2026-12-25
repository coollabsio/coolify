create table "integration_tokens" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "team_id" bigint not null,
    "provider" varchar(255) not null,
    "name" varchar(255) not null,
    "token" text not null,
    "capabilities" json not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "integration_tokens" add constraint "integration_tokens_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
create index "integration_tokens_team_id_provider_index" on "integration_tokens" ("team_id", "provider");
alter table "integration_tokens" add constraint "integration_tokens_uuid_unique" unique ("uuid");
