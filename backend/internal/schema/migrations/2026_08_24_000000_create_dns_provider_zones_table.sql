create table "dns_provider_zones" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "integration_token_id" bigint not null,
    "provider_zone_id" varchar(255) not null,
    "name" varchar(255) not null,
    "account_id" varchar(255) null,
    "account_name" varchar(255) null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "dns_provider_zones" add constraint "dns_provider_zones_integration_token_id_foreign" foreign key ("integration_token_id") references "integration_tokens" ("id") on delete cascade;
alter table "dns_provider_zones" add constraint "dns_provider_zones_integration_token_id_provider_zone_id_unique" unique ("integration_token_id", "provider_zone_id");
create index "dns_provider_zones_name_index" on "dns_provider_zones" ("name");
alter table "dns_provider_zones" add constraint "dns_provider_zones_uuid_unique" unique ("uuid");
