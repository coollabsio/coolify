create table "project_settings" (
    "id" bigserial not null primary key,
    "wildcard_domain" varchar(255) null,
    "project_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
