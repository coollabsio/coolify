create table "service_template_revisions" (
    "id" bigserial not null primary key,
    "service_id" bigint not null,
    "docker_compose_raw" text not null,
    "template_reference_hash" varchar(255) null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "service_template_revisions" add constraint "service_template_revisions_service_id_foreign" foreign key ("service_id") references "services" ("id") on delete cascade;
create index "service_template_revisions_service_id_id_index" on "service_template_revisions" ("service_id", "id");
