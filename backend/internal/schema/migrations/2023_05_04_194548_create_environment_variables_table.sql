create table "environment_variables" (
    "id" bigserial not null primary key,
    "key" varchar(255) not null,
    "value" varchar(255) null,
    "is_build_time" boolean not null default '0',
    "is_preview" boolean not null default '0',
    "application_id" bigint null,
    "service_id" bigint null,
    "database_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "environment_variables" add constraint "environment_variables_key_application_id_is_build_time_is_preview_unique" unique ("key", "application_id", "is_build_time", "is_preview");
alter table "environment_variables" add constraint "environment_variables_key_service_id_is_build_time_is_preview_unique" unique ("key", "service_id", "is_build_time", "is_preview");
alter table "environment_variables" add constraint "environment_variables_key_database_id_is_build_time_is_preview_unique" unique ("key", "database_id", "is_build_time", "is_preview");
