alter table "applications" add column "config_key" varchar(63) null;
alter table "applications" add constraint "applications_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "services" add column "config_key" varchar(63) null;
alter table "services" add constraint "services_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_postgresqls" add column "config_key" varchar(63) null;
alter table "standalone_postgresqls" add constraint "standalone_postgresqls_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_mysqls" add column "config_key" varchar(63) null;
alter table "standalone_mysqls" add constraint "standalone_mysqls_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_mariadbs" add column "config_key" varchar(63) null;
alter table "standalone_mariadbs" add constraint "standalone_mariadbs_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_mongodbs" add column "config_key" varchar(63) null;
alter table "standalone_mongodbs" add constraint "standalone_mongodbs_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_redis" add column "config_key" varchar(63) null;
alter table "standalone_redis" add constraint "standalone_redis_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_keydbs" add column "config_key" varchar(63) null;
alter table "standalone_keydbs" add constraint "standalone_keydbs_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_dragonflies" add column "config_key" varchar(63) null;
alter table "standalone_dragonflies" add constraint "standalone_dragonflies_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_clickhouses" add column "config_key" varchar(63) null;
alter table "standalone_clickhouses" add constraint "standalone_clickhouses_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "standalone_sqlites" add column "config_key" varchar(63) null;
alter table "standalone_sqlites" add constraint "standalone_sqlites_environment_id_config_key_unique" unique ("environment_id", "config_key");
alter table "environment_variables" add column "config_meta" json null;
alter table "services" add column "config_meta" json null;
alter table "application_settings" add column "has_unlinked_config_file" boolean not null default '0';
create table "environment_config_links" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "environment_id" bigint not null,
    "mode" varchar(16) not null,
    "source_type" varchar(255) null,
    "source_id" bigint null,
    "private_key_id" bigint null,
    "repository" varchar(255) null,
    "branch" varchar(255) null,
    "file_path" varchar(255) not null default 'coolify.json',
    "read_server_id" bigint null,
    "destination_type" varchar(255) null,
    "destination_id" bigint null,
    "webhook_secret" text null,
    "auto_apply" boolean not null default '1',
    "suspended_at" timestamp(0) without time zone null,
    "suspended_by" bigint null,
    "created_by" bigint null,
    "pending_commit_sha" varchar(255) null,
    "pending_held_deployments" json null,
    "pending_pushed_at" timestamp(0) without time zone null,
    "last_applied_revision_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "environment_config_links" add constraint "environment_config_links_environment_id_foreign" foreign key ("environment_id") references "environments" ("id") on delete cascade;
create index "environment_config_links_source_type_source_id_index" on "environment_config_links" ("source_type", "source_id");
alter table "environment_config_links" add constraint "environment_config_links_private_key_id_foreign" foreign key ("private_key_id") references "private_keys" ("id") on delete set null;
alter table "environment_config_links" add constraint "environment_config_links_read_server_id_foreign" foreign key ("read_server_id") references "servers" ("id") on delete set null;
create index "environment_config_links_destination_type_destination_id_index" on "environment_config_links" ("destination_type", "destination_id");
alter table "environment_config_links" add constraint "environment_config_links_suspended_by_foreign" foreign key ("suspended_by") references "users" ("id") on delete set null;
alter table "environment_config_links" add constraint "environment_config_links_created_by_foreign" foreign key ("created_by") references "users" ("id") on delete set null;
alter table "environment_config_links" add constraint "environment_config_links_uuid_unique" unique ("uuid");
alter table "environment_config_links" add constraint "environment_config_links_environment_id_unique" unique ("environment_id");
create table "environment_config_revisions" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "link_id" bigint not null,
    "trigger" varchar(16) not null,
    "commit_sha" varchar(255) null,
    "file_hash" varchar(64) null,
    "file_contents" text null,
    "created_by" bigint null,
    "state_hash" varchar(64) null,
    "format_version" smallint null,
    "plan" json null,
    "status" varchar(24) not null,
    "error" text null,
    "approved_by" bigint null,
    "approved_at" timestamp(0) without time zone null,
    "delete_data" json null,
    "held_deployments" json null,
    "started_at" timestamp(0) without time zone null,
    "applied_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "environment_config_revisions" add constraint "environment_config_revisions_link_id_foreign" foreign key ("link_id") references "environment_config_links" ("id") on delete cascade;
alter table "environment_config_revisions" add constraint "environment_config_revisions_created_by_foreign" foreign key ("created_by") references "users" ("id") on delete set null;
alter table "environment_config_revisions" add constraint "environment_config_revisions_approved_by_foreign" foreign key ("approved_by") references "users" ("id") on delete set null;
alter table "environment_config_revisions" add constraint "environment_config_revisions_uuid_unique" unique ("uuid");
create index "environment_config_revisions_status_index" on "environment_config_revisions" ("status");
