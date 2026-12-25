create table "gitea_apps" (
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
    "client_id" text null,
    "client_secret" text null,
    "access_token" text null,
    "refresh_token" text null,
    "expires_at" integer null,
    "redirect_uri" varchar(255) null,
    "webhook_secret" text null,
    "private_key_id" bigint null,
    "team_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "gitea_apps" add constraint "gitea_apps_uuid_unique" unique ("uuid");
