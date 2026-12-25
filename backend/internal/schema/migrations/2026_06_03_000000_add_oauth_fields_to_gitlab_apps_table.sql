alter table "gitlab_apps" add column "client_id" text null;
alter table "gitlab_apps" add column "client_secret" text null;
alter table "gitlab_apps" add column "access_token" text null;
alter table "gitlab_apps" add column "refresh_token" text null;
alter table "gitlab_apps" add column "expires_at" integer null;
alter table "gitlab_apps" add column "redirect_uri" varchar(255) null;
