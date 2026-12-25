create table "application_previews" (
    "id" bigserial not null primary key,
    "uuid" varchar(255) not null,
    "pull_request_id" integer not null,
    "pull_request_html_url" varchar(255) not null,
    "pull_request_issue_comment_id" integer null,
    "fqdn" varchar(255) null,
    "status" varchar(255) not null default 'exited',
    "application_id" bigint not null,
    "created_at" timestamp(0) without time zone null,
    "updated_at" timestamp(0) without time zone null
);
alter table "application_previews" add constraint "application_previews_uuid_unique" unique ("uuid");
alter table "application_previews" add constraint "application_previews_fqdn_unique" unique ("fqdn");
