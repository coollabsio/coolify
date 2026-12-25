create table "gitlab_apps" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "name" varchar(255) not null,
    "organization" varchar(255) null,
    "api_url" varchar(255) not null,
    "html_url" varchar(255) not null,
    "custom_port" integer not null default '22',
    "custom_user" varchar(255) not null default 'git',
    "is_system_wide" boolean not null default '0',
    "is_public" boolean not null default '0',
    "app_id" integer null,
    "app_secret" varchar(255) null,
    "oauth_id" integer null,
    "group_name" varchar(255) null,
    "public_key" text null,
    "webhook_token" text null,
    "deploy_key_id" integer null,
    "private_key_id" bigint null,
    "team_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "gitlab_apps" add constraint "gitlab_apps_uuid_unique" unique ("uuid");
