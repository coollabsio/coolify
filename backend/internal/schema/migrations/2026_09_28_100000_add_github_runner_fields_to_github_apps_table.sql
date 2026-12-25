alter table "github_apps" add column "organization_self_hosted_runners" varchar(255) null;
alter table "github_apps" add column "actions" varchar(255) null;
alter table "github_apps" add column "webhook_events" json null;
alter table "github_apps" add column "runner_group_id" bigint null;
