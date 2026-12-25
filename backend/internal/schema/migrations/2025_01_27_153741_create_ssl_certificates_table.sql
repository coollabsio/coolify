create table "ssl_certificates" (
    "id" bigserial not null primary key,
    "ssl_certificate" text not null,
    "ssl_private_key" text not null,
    "configuration_dir" text null,
    "mount_path" text null,
    "resource_type" varchar(255) null,
    "resource_id" bigint null,
    "server_id" bigint not null,
    "common_name" text not null,
    "subject_alternative_names" json null,
    "valid_until" timestamp(0) without time zone not null,
    "is_ca_certificate" boolean not null default '0',
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "ssl_certificates" add constraint "ssl_certificates_server_id_foreign" foreign key ("server_id") references "servers" ("id");
