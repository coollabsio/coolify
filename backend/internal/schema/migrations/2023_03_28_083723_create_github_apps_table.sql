create table "github_apps" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "organization" varchar(255) null,
    "api_url" varchar(255) not null,
    "html_url" varchar(255) not null,
    "custom_user" varchar(255) not null default 'git',
    "custom_port" integer not null default '22',
    "app_id" integer null,
    "installation_id" integer null,
    "client_id" varchar(255) null,
    "client_secret" text null,
    "webhook_secret" text null,
    "is_system_wide" boolean not null default '0',
    "is_public" boolean not null default '0',
    "private_key_id" bigint null,
    "team_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "github_apps" add constraint "github_apps_uuid_unique" unique ("uuid");
