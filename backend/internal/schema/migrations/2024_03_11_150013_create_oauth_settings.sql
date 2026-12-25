create table "oauth_settings" (
    "id" bigserial not null primary key,
    "provider" varchar(255) not null,
    "enabled" boolean not null default '0',
    "client_id" varchar(255) null,
    "client_secret" text null,
    "redirect_uri" varchar(255) null,
    "tenant" varchar(255) null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "oauth_settings" add constraint "oauth_settings_provider_unique" unique ("provider");
