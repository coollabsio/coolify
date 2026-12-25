alter table "services" add column "destination_type" varchar(255) null;
alter table "services" add column "destination_id" bigint null;
create index "services_destination_type_destination_id_index" on "services" ("destination_type", "destination_id");
