create table "managed_dns_records" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "team_id" bigint not null,
    "integration_token_id" bigint not null,
    "dns_provider_zone_id" bigint not null,
    "resource_type" varchar(255) null,
    "resource_id" bigint null,
    "provider_record_id" varchar(255) not null,
    "type" varchar(16) not null,
    "name" varchar(255) not null,
    "content" varchar(255) not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "managed_dns_records" add constraint "managed_dns_records_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "managed_dns_records" add constraint "managed_dns_records_integration_token_id_foreign" foreign key ("integration_token_id") references "integration_tokens" ("id") on delete cascade;
alter table "managed_dns_records" add constraint "managed_dns_records_dns_provider_zone_id_foreign" foreign key ("dns_provider_zone_id") references "dns_provider_zones" ("id") on delete cascade;
create index "managed_dns_records_resource_type_resource_id_index" on "managed_dns_records" ("resource_type", "resource_id");
alter table "managed_dns_records" add constraint "managed_dns_records_dns_provider_zone_id_provider_record_id_unique" unique ("dns_provider_zone_id", "provider_record_id");
create index "managed_dns_records_team_id_name_index" on "managed_dns_records" ("team_id", "name");
alter table "managed_dns_records" add constraint "managed_dns_records_uuid_unique" unique ("uuid");
