create table "environments" (
    "id" bigserial not null primary key,
    "name" varchar(255) not null,
    "project_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "environments" add constraint "environments_name_project_id_unique" unique ("name", "project_id");
