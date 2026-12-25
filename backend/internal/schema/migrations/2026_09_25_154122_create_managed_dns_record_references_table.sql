create table "managed_dns_record_references" (
    "id" bigserial not null primary key,
    "managed_dns_record_id" bigint not null,
    "resource_type" varchar(255) not null,
    "resource_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "managed_dns_record_references" add constraint "managed_dns_record_references_managed_dns_record_id_foreign" foreign key ("managed_dns_record_id") references "managed_dns_records" ("id") on delete cascade;
create index "managed_dns_record_references_resource_type_resource_id_index" on "managed_dns_record_references" ("resource_type", "resource_id");
alter table "managed_dns_record_references" add constraint "managed_dns_record_references_unique" unique ("managed_dns_record_id", "resource_type", "resource_id");
insert into "managed_dns_record_references" ("managed_dns_record_id", "resource_type", "resource_id", "created_at", "updated_at")
    select "id", "resource_type", "resource_id", date_trunc('second', now()), date_trunc('second', now()) from "managed_dns_records"
    where "resource_type" is not null and "resource_id" is not null order by "id";
drop index "managed_dns_records_resource_type_resource_id_index";
alter table "managed_dns_records"
    drop column "resource_type",
    drop column "resource_id";
