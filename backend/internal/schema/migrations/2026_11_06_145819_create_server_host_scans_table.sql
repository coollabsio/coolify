create table "server_host_scans" (
    "id" bigserial not null primary key,
    "server_id" bigint not null,
    "error_code" varchar(255) null,
    "error_context" jsonb null,
    "eol" jsonb null,
    "summary" jsonb null,
    "findings" jsonb null,
    "findings_truncated" boolean not null default '0',
    "grype_db_built_at" timestamp(0) without time zone null,
    "scanned_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "server_host_scans" add constraint "server_host_scans_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete cascade;
alter table "server_host_scans" add constraint "server_host_scans_server_id_unique" unique ("server_id");
