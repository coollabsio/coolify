alter table "application_deployment_queues" add column "scan_gate_result" jsonb null;
alter table "application_deployment_queues" add column "scan_gate_bypassed_by" bigint null;
alter table "application_deployment_queues" add constraint "application_deployment_queues_scan_gate_bypassed_by_foreign" foreign key ("scan_gate_bypassed_by") references "users" ("id") on delete set null;
create table "image_scan_policies" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "scope_type" varchar(255) null,
    "scope_id" bigint null,
    "gate_mode" varchar(255) null,
    "on_scan_error" varchar(255) null,
    "count_medium" boolean null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "image_scan_policies" add constraint "image_scan_policies_scope_type_scope_id_unique" unique ("scope_type", "scope_id");
alter table "image_scan_policies" add constraint "image_scan_policies_uuid_unique" unique ("uuid");
insert into "image_scan_policies" ("uuid", "scope_type", "scope_id", "gate_mode", "on_scan_error", "count_medium", "created_at", "updated_at") values (substr(md5(gen_random_uuid()::text), 1, 24), null, null, 'off', 'deploy', false, date_trunc('second', now()), date_trunc('second', now()));
create table "image_scan_ignores" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "team_id" bigint not null,
    "resource_type" varchar(255) null,
    "resource_id" bigint null,
    "vulnerability_id" varchar(64) null,
    "package" varchar(214) null,
    "reason" varchar(500) not null,
    "expires_at" timestamp(0) without time zone null,
    "created_by" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "image_scan_ignores" add constraint "image_scan_ignores_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
create index "image_scan_ignores_resource_type_resource_id_index" on "image_scan_ignores" ("resource_type", "resource_id");
alter table "image_scan_ignores" add constraint "image_scan_ignores_created_by_foreign" foreign key ("created_by") references "users" ("id") on delete set null;
create index "image_scan_ignores_team_id_resource_type_resource_id_index" on "image_scan_ignores" ("team_id", "resource_type", "resource_id");
alter table "image_scan_ignores" add constraint "image_scan_ignores_uuid_unique" unique ("uuid");
create table "image_sboms" (
    "id" bigserial not null primary key,
    "server_id" bigint not null,
    "image_id" varchar(80) not null,
    "platform" varchar(32) not null,
    "packages" jsonb not null,
    "packages_truncated" boolean not null default '0',
    "last_used_at" timestamp(0) without time zone not null
);
alter table "image_sboms" add constraint "image_sboms_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete cascade;
alter table "image_sboms" add constraint "image_sboms_server_id_image_id_unique" unique ("server_id", "image_id");
create table "image_scans" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "server_id" bigint not null,
    "image_sbom_id" bigint null,
    "image_id" varchar(80) not null,
    "repo_digest" varchar(80) null,
    "resource_type" varchar(255) not null,
    "resource_id" bigint not null,
    "image_ref" varchar(512) not null,
    "deployment_queue_id" bigint null,
    "status" varchar(255) not null,
    "error_code" varchar(255) null,
    "error_context" jsonb null,
    "summary" jsonb null,
    "findings" jsonb null,
    "candidates" jsonb null,
    "base_image_ref" varchar(512) null,
    "builds_image" boolean not null default '0',
    "is_baseline" boolean not null default '1',
    "grype_db_built_at" timestamp(0) without time zone null,
    "scanned_at" timestamp(0) without time zone null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "image_scans" add constraint "image_scans_server_id_foreign" foreign key ("server_id") references "servers" ("id") on delete cascade;
alter table "image_scans" add constraint "image_scans_image_sbom_id_foreign" foreign key ("image_sbom_id") references "image_sboms" ("id") on delete set null;
create index "image_scans_resource_type_resource_id_index" on "image_scans" ("resource_type", "resource_id");
alter table "image_scans" add constraint "image_scans_deployment_queue_id_foreign" foreign key ("deployment_queue_id") references "application_deployment_queues" ("id") on delete set null;
alter table "image_scans" add constraint "image_scans_resource_type_resource_id_image_id_unique" unique ("resource_type", "resource_id", "image_id");
create index "image_scans_server_id_image_id_index" on "image_scans" ("server_id", "image_id");
alter table "image_scans" add constraint "image_scans_uuid_unique" unique ("uuid");
create table "image_scan_notification_states" (
    "id" bigserial not null primary key,
    "resource_type" varchar(255) not null,
    "resource_id" bigint not null,
    "team_id" bigint not null,
    "notified_ids" jsonb null,
    "notified_candidates" jsonb null,
    "digest_ids" jsonb null,
    "is_baseline" boolean not null default '1',
    "check_reported" boolean not null default '0',
    "held_digests" smallint not null default '0',
    "baseline_deployment_queue_id" bigint null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "image_scan_notification_states" add constraint "image_scan_notification_states_team_id_foreign" foreign key ("team_id") references "teams" ("id") on delete cascade;
alter table "image_scan_notification_states" add constraint "image_scan_notification_states_resource_type_resource_id_unique" unique ("resource_type", "resource_id");
alter table "server_settings" add column "is_image_scan_enabled" boolean not null default '0';
alter table "server_settings" add column "image_candidate_scans_today" integer not null default '0';
alter table "server_settings" add column "image_candidate_scans_date" date null;
alter table "teams" add column "scan_images_on_new_servers" boolean not null default '0';
alter table "application_settings" add column "is_image_scan_enabled" boolean not null default '1';
alter table "application_settings" add column "image_builds_by_team" boolean null;
alter table "applications" add column "docker_compose_image_overrides" json null;
alter table "email_notification_settings" add column "image_vulnerabilities_email_notifications" boolean not null default '1';
alter table "discord_notification_settings" add column "image_vulnerabilities_discord_notifications" boolean not null default '0';
alter table "telegram_notification_settings" add column "image_vulnerabilities_telegram_notifications" boolean not null default '0';
alter table "slack_notification_settings" add column "image_vulnerabilities_slack_notifications" boolean not null default '0';
alter table "pushover_notification_settings" add column "image_vulnerabilities_pushover_notifications" boolean not null default '0';
alter table "webhook_notification_settings" add column "image_vulnerabilities_webhook_notifications" boolean not null default '0';
alter table "telegram_notification_settings" add column "telegram_notifications_image_vulnerabilities_thread_id" text null;
