alter table "application_settings" add column "is_pr_deployments_public_approval_required" boolean not null default '1';
alter table "application_previews" add column "is_fork_pull_request" boolean null;
alter table "application_previews" add column "pending_approval_commit" varchar(255) null;
alter table "application_previews" add column "approved_commit" varchar(255) null;
alter table "application_previews" add column "approved_at" timestamp(0) without time zone null;
