alter table "github_runner_executions" add column "is_pull_request" boolean not null default '0';
